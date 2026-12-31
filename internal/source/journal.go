package source

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/gob"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
)

// JournalStore holds disposable metadata for the live window, independent
// of the historical cutoff. A store miss or write failure must never turn
// into a missing source. Keys are opaque, including the source root.
type JournalStore interface {
	LoadJournal(context.Context, SourceID, string) []byte
	SaveJournal(context.Context, SourceID, string, []byte)
}

// JournalIdentity distinguishes same-size replacements in the in-memory
// cache, even when a file copy preserved the previous modification time.
func JournalIdentity(st os.FileInfo) string {
	dev, ino := journalFileID(st)
	return fmt.Sprintf("%d:%d", dev, ino)
}

// LineRef locates the original record without copying display data into the
// cache. Number counts all lines, including blank and malformed records.
type LineRef struct {
	Offset int64
	Length int
	Number int
}

func (l LineRef) Read(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if l.Offset < 0 || l.Length <= 0 || int64(l.Length) > st.Size()-l.Offset {
		return "", io.ErrUnexpectedEOF
	}
	buf := make([]byte, l.Length)
	if _, err := f.ReadAt(buf, l.Offset); err != nil {
		return "", err
	}
	return string(buf), nil
}

// A checkpoint always ends after a newline. Its records must be a projection
// explicitly safe to persist. Restore them into a separate slice before
// sorting, since checkpoint order and line numbers are file-relative.
type journalPrefix[T any] struct {
	Offset, Size, Modified int64
	Device, Inode          uint64
	Lines                  int
	Anchor                 [32]byte
	Malformed, Unsupported int64
	Records                []T
}

type Journal[T any] struct {
	prefixes Recent[*journalPrefix[T]]
}

func (j *Journal[T]) Clear() { j.prefixes.Clear() }

// JournalRead describes just this scan. Bytes excludes the small validation
// samples and on-demand reads of labels. The optional tail is visible to
// this scan but never becomes part of the reusable prefix.
type JournalRead[T any] struct {
	Records                []T
	Malformed, Unsupported int64
	Start, Bytes           int64
}

const (
	journalVersion     = 1
	journalAnchorBytes = 4096
	maxJournalBytes    = 32 << 20
)

var journalEncoder = sync.OnceValues(func() (*zstd.Encoder, error) {
	return zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest), zstd.WithEncoderConcurrency(1))
})
var journalDecoder = sync.OnceValues(func() (*zstd.Decoder, error) {
	return zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(maxJournalBytes))
})

func encodePrefix[T any](p *journalPrefix[T]) ([]byte, int64) {
	var b bytes.Buffer
	if err := gob.NewEncoder(&b).Encode(p); err != nil || b.Len() > maxJournalBytes {
		return nil, 0
	}
	enc, err := journalEncoder()
	if err != nil {
		return nil, 0
	}
	return enc.EncodeAll(b.Bytes(), nil), int64(b.Len())
}

func decodePrefix[T any](encoded []byte) (*journalPrefix[T], int64) {
	if len(encoded) == 0 {
		return nil, 0
	}
	dec, err := journalDecoder()
	if err != nil {
		return nil, 0
	}
	raw, err := dec.DecodeAll(encoded, nil)
	if err != nil || len(raw) > maxJournalBytes {
		return nil, 0
	}
	var p journalPrefix[T]
	if err := gob.NewDecoder(bytes.NewReader(raw)).Decode(&p); err != nil {
		return nil, 0
	}
	return &p, int64(len(raw))
}

// Check continuity before seeking. File identity detects rotation even
// when an editor preserves mtime and size. Boundary samples also detect
// truncation followed by regrowth under the same inode.
func journalAnchor(f *os.File, end int64) ([32]byte, error) {
	var data [3 * journalAnchorBytes]byte
	n := min(end, journalAnchorBytes)
	positions := []int64{0, (end - n) / 2, end - n}
	for i, pos := range positions {
		if i > 0 && pos == positions[i-1] {
			continue
		}
		if _, err := f.ReadAt(data[i*journalAnchorBytes:i*journalAnchorBytes+int(n)], pos); err != nil {
			return [32]byte{}, err
		}
	}
	return sha256.Sum256(data[:]), nil
}

func (p *journalPrefix[T]) matches(f *os.File, st os.FileInfo, dev, ino uint64) bool {
	if p == nil || p.Offset <= 0 || p.Offset > p.Size || p.Size > st.Size() || p.Lines < 1 ||
		p.Device != dev || p.Inode != ino || ino == 0 {
		return false
	}
	mtime := st.ModTime().UnixNano()
	if mtime < p.Modified || (p.Size == st.Size() && mtime != p.Modified) {
		return false
	}
	anchor, err := journalAnchor(f, p.Offset)
	return err == nil && p.Anchor == anchor
}

func journalKey(id SourceID, path string) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("%d/%s/%s", journalVersion, id, path)))
	return hex.EncodeToString(digest[:])
}

// JournalSeed lets the cold indexer prime the live window in the same
// pass. It never restores a previous prefix during a requested rebuild.
type JournalSeed[T any] struct{ p journalPrefix[T] }

func (b *JournalSeed[T]) Next(length int, bad, unsupported bool) LineRef {
	p := &b.p
	p.Lines++
	ref := LineRef{Number: p.Lines, Offset: p.Offset, Length: length}
	p.Offset += int64(length)
	if bad {
		p.Malformed++
	}
	if unsupported {
		p.Unsupported++
	}
	return ref
}

func (b *JournalSeed[T]) Add(r T) { b.p.Records = append(b.p.Records, r) }

func (b *JournalSeed[T]) Save(ctx context.Context, store JournalStore, id SourceID, f *os.File, size int64, mtime time.Time) {
	p := &b.p
	if p.Offset == 0 || ctx.Err() != nil {
		return
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() < size || (st.Size() == size && !st.ModTime().Equal(mtime)) {
		return
	}
	p.Device, p.Inode = journalFileID(st)
	if p.Inode == 0 {
		return
	}
	p.Size, p.Modified = size, mtime.UnixNano()
	p.Anchor, err = journalAnchor(f, p.Offset)
	if err != nil {
		return
	}
	if data, n := encodePrefix(p); n > 0 {
		store.SaveJournal(ctx, id, journalKey(id, f.Name()), data)
	}
}

// Read resumes plain append-only JSONL. The caller supplies discovery's
// size and mtime so an in-flight write cannot extend this scan indefinitely.
// parse returns (projection, retained, malformed, unsupported).
func (j *Journal[T]) Read(ctx context.Context, store JournalStore, id SourceID, path string, size int64, mtime time.Time, generation uint64,
	parse func(LineRef, string) (T, bool, bool, bool)) (JournalRead[T], error) {
	var result JournalRead[T]
	if err := ctx.Err(); err != nil {
		return result, err
	}
	f, err := os.Open(path)
	if err != nil {
		return result, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return result, err
	}
	if !st.Mode().IsRegular() || st.Size() < size || size < 0 || (st.Size() == size && !st.ModTime().Equal(mtime)) {
		return result, errors.New("transcript changed during discovery")
	}
	dev, ino := journalFileID(st)
	key := journalKey(id, path)
	prefix, hit := j.prefixes.Get(key, "", generation)
	var weight int64
	if !hit && store != nil {
		prefix, weight = decodePrefix[T](store.LoadJournal(ctx, id, key))
	}
	var p journalPrefix[T]
	if prefix.matches(f, st, dev, ino) && prefix.Size <= size {
		p = *prefix
		if !hit {
			j.prefixes.Put(key, "", generation, prefix, weight*3)
		}
	}
	result.Start, result.Bytes = p.Offset, size-p.Offset
	if p.Offset == size {
		result.Records, result.Malformed, result.Unsupported = p.Records, p.Malformed, p.Unsupported
		return result, nil
	}
	// Do not mutate the memoized slice, even when append could reuse capacity.
	p.Records = p.Records[:len(p.Records):len(p.Records)]
	reader := bufio.NewReaderSize(io.NewSectionReader(f, p.Offset, size-p.Offset), 128<<10)
	for {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		line, readErr := reader.ReadString('\n')
		if readErr != nil && readErr != io.EOF {
			return result, readErr
		}
		if len(line) > 0 {
			ref := LineRef{Offset: p.Offset, Length: len(line), Number: p.Lines + 1}
			item, ok, bad, unsupported := parse(ref, line)
			if readErr == io.EOF {
				if ok {
					result.Records = append(p.Records, item)
				}
				if bad {
					result.Malformed++
				}
				if unsupported {
					result.Unsupported++
				}
				break
			}
			p.Lines++
			p.Offset += int64(len(line))
			if ok {
				p.Records = append(p.Records, item)
			}
			if bad {
				p.Malformed++
			}
			if unsupported {
				p.Unsupported++
			}
		}
		if readErr == io.EOF {
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	after, err := os.Stat(path)
	if err != nil {
		return result, err
	}
	if !os.SameFile(st, after) || after.Size() < size || after.Size() == st.Size() && !after.ModTime().Equal(st.ModTime()) {
		return result, errors.New("transcript changed while reading")
	}
	if result.Records == nil {
		result.Records = p.Records
	}
	result.Malformed += p.Malformed
	result.Unsupported += p.Unsupported
	if p.Offset == result.Start || ino == 0 {
		return result, nil
	}
	p.Size, p.Modified, p.Device, p.Inode = size, mtime.UnixNano(), dev, ino
	p.Anchor, err = journalAnchor(f, p.Offset)
	if err != nil {
		return result, err
	}
	if encoded, n := encodePrefix(&p); n > 0 {
		j.prefixes.Put(key, "", generation, &p, n*3)
		if store != nil && ctx.Err() == nil {
			store.SaveJournal(ctx, id, key, encoded)
		}
	}
	return result, nil
}
