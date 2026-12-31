package cache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/gob"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"

	"opencode-dashboard/internal/source"
)

// The byte budget applies to input, not a promise about process RSS. A
// dependency component larger than the budget is admitted on its own.
const (
	batchTarget  = 16 << 20
	batchBudget  = 1024 << 20
	batchReaders = 4
)

type batch struct {
	diag            source.SourceDiagnostics
	units           []int
	size            int64
	key, signature  string
	identities      []string
	names           map[string]source.ProjectName
	messages, tools int
	reused          bool
}

type preparedBatches struct {
	published                 func(source.SourceDiagnostics)
	progress                  func(SyncProgress)
	diag                      source.SourceDiagnostics
	run                       string
	parts                     []*batch
	messages, requests, tools int
}

func makeBatch(plan source.BatchPlan, units []int) *batch {
	key, signature := sha256.New(), sha256.New()
	b := &batch{units: units}
	for _, i := range units {
		u := plan.Units[i]
		fmt.Fprintf(key, "%q\n", u.Key)
		fmt.Fprintf(signature, "%q\n", u.Signature)
		b.size += u.Bytes
	}
	b.key = fmt.Sprintf("%x", key.Sum(nil))
	b.signature = fmt.Sprintf("%x", signature.Sum(nil))
	return b
}

func planBatches(plan source.BatchPlan) []*batch {
	var parts []*batch
	var units []int
	var size int64
	for i, u := range plan.Units {
		if len(units) > 0 && (size+u.Bytes > batchTarget || len(units) >= 128) {
			parts = append(parts, makeBatch(plan, units))
			units = nil
			size = 0
		}
		units = append(units, i)
		size += u.Bytes
	}
	if len(units) > 0 {
		parts = append(parts, makeBatch(plan, units))
	}
	return parts
}

type batchInfo struct {
	Diagnostics     source.SourceDiagnostics
	Identities      []string
	Names           map[string]source.ProjectName
	Messages, Tools int
}

func (s *Store) stage(ctx context.Context, sourceID, run string, window syncWindow, plan source.BatchPlan, b *batch, encoder *zstd.Encoder) error {
	var meta []byte
	err := s.db.QueryRowContext(ctx, `SELECT identities FROM source_units
 WHERE source_id=? AND run_key=? AND unit_key=? AND signature=? AND payload IS NOT NULL`, sourceID, run, b.key, b.signature).Scan(&meta)
	if err == nil {
		var prior batchInfo
		if json.Unmarshal(meta, &prior) == nil {
			b.diag = prior.Diagnostics
			b.names = prior.Names
			b.identities, b.messages, b.tools, b.reused = prior.Identities, prior.Messages, prior.Tools, true
			return nil
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	data, ids, err := plan.Load(ctx, b.units)
	if err != nil {
		return err
	}
	payload, _, err := payloadFromData(ctx, data, sourcePayload{}, sourceID, window, nil)
	if err != nil {
		return err
	}
	// Never serialize the provider's session titles, message content or
	// display paths. Only the projection used by the cache writer is staged.
	b.messages, b.tools = len(payload.Messages), len(payload.Tools)
	for _, id := range ids {
		b.identities = append(b.identities, fmt.Sprintf("%x", sha256.Sum256([]byte(id))))
	}
	b.diag = data.Diagnostics
	b.names = data.ProjectNames
	meta, err = json.Marshal(batchInfo{Diagnostics: b.diag, Identities: b.identities, Messages: b.messages, Tools: b.tools, Names: b.names})
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(payload); err != nil {
		return err
	}
	compressed := encoder.EncodeAll(buf.Bytes(), nil)
	if err := s.beginWrite(ctx); err != nil {
		return err
	}
	defer s.endWrite()
	_, err = s.db.ExecContext(ctx, `INSERT OR REPLACE INTO source_units
 (source_id,run_key,unit_key,signature,identities,payload) VALUES(?,?,?,?,?,?)`,
		sourceID, run, b.key, b.signature, meta, compressed)
	return err
}

func (s *Store) prepareBatches(ctx context.Context, src source.BatchSource, info source.SourceInfo, window syncWindow, progress func(SyncProgress)) (*preparedBatches, error) {
	if err := s.batchLoad.Acquire(ctx); err != nil {
		return nil, err
	}
	defer s.batchLoad.Release()
	sourceID := string(info.ID)
	progress(SyncProgress{SourceID: sourceID, Phase: "plan"})
	plan, err := src.ConsolidationPlan(ctx, periodForWindow(window))
	if err != nil {
		return nil, err
	}
	if plan.Close != nil {
		defer plan.Close()
	}
	run := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d/%d/%q/%q/%d", schemaVersion, dataVersion, info.Path, rebuildIdentity(info), window.Cutoff.UnixMilli()))))
	if err := s.beginWrite(ctx); err != nil {
		return nil, err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM source_units WHERE source_id=? AND run_key<>?`, sourceID, run)
	s.endWrite()
	if err != nil {
		return nil, err
	}
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest), zstd.WithEncoderConcurrency(1))
	if err != nil {
		return nil, err
	}
	defer encoder.Close()
	jobs := planBatches(plan)
	result := &preparedBatches{run: run, published: plan.Published, progress: progress, diag: info.Diagnostics}
	result.diag.MalformedLines = 0
	result.diag.UnsupportedEvents = 0
	result.diag.Status = "ok"
	result.diag.Reason = ""
	done, reused := 0, 0
	// A plan can group related transcripts or split a database by time.
	// Its units are not sessions. Report the actual batches we read.
	reading := SyncProgress{SourceID: sourceID, Phase: "batches", Total: int64(len(jobs))}
	progress(reading)
	// A single group of related transcripts can take tens of seconds.
	// Serialize reports from parallel readers and limit intermediate updates
	// to once a second. Only completed batches contribute message/tool counts.
	var readMu sync.Mutex
	lastReport := time.Now()
	readCtx := source.WithBatchReadProgress(ctx, func(n int) {
		readMu.Lock()
		defer readMu.Unlock()
		reading.BytesRead += uint64(n)
		if time.Since(lastReport) >= time.Second {
			progress(reading)
			lastReport = time.Now()
		}
	})
	for len(jobs) > 0 {
		end := 1
		size := jobs[0].size
		for plan.Close == nil && end < len(jobs) && end < batchReaders && size+jobs[end].size <= batchBudget {
			size += jobs[end].size
			end++
		}
		wave := jobs[:end]
		waveCtx, cancel := context.WithCancel(readCtx)
		var wg sync.WaitGroup
		var once sync.Once
		for _, b := range wave {
			wg.Go(func() {
				if failure := s.stage(waveCtx, sourceID, run, window, plan, b, encoder); failure != nil {
					once.Do(func() { err = failure; cancel() })
				}
			})
		}
		wg.Wait()
		cancel()
		if err != nil {
			return nil, err
		}
		for _, b := range wave {
			done += len(b.units)
			reading.Done++
			reading.Messages += b.messages
			reading.Tools += b.tools
			if b.reused {
				reused += len(b.units)
			}
		}
		progress(reading)
		lastReport = time.Now()
		jobs = jobs[end:]
		result.parts = append(result.parts, wave...)
	}
	// A copied transcript can have a different file name. Merge all such
	// overlaps before writing so neither deduplication nor tool joins are split.
	groups := source.Connected(result.parts, func(b *batch) []string { return b.identities })
	if len(groups) < len(result.parts) {
		progress(SyncProgress{SourceID: sourceID, Phase: "merge"})
	}
	result.parts = nil
	for _, group := range groups {
		b := group[0]
		if len(group) > 1 {
			var units []int
			for _, part := range group {
				units = append(units, part.units...)
			}
			b = makeBatch(plan, units)
			if err := s.stage(ctx, sourceID, run, window, plan, b, encoder); err != nil {
				return nil, err
			}
		}
		result.parts = append(result.parts, b)
		result.diag.MalformedLines += b.diag.MalformedLines
		result.diag.UnsupportedEvents += b.diag.UnsupportedEvents
		if b.diag.Status != "" && b.diag.Status != "ok" {
			result.diag.Status = b.diag.Status
		}
		if result.diag.Reason == "" {
			result.diag.Reason = b.diag.Reason
		}
		result.messages += b.messages
		result.tools += b.tools
	}
	s.logger.Info("cache batches ready", "source", sourceID, "units", done, "resumed", reused, "batches", len(result.parts))
	return result, nil
}

func (p *preparedBatches) publish(ctx context.Context, tx *sql.Tx, sourceID string) error {
	decoder, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1))
	if err != nil {
		return err
	}
	defer decoder.Close()
	names := make(map[string]source.ProjectName)
	for _, b := range p.parts {
		for id, obs := range b.names {
			if prev, ok := names[id]; !ok || obs.Before(prev) {
				names[id] = obs
			}
		}
	}
	writing := SyncProgress{SourceID: sourceID, Phase: "write", Total: int64(p.messages)}
	for _, b := range p.parts {
		var compressed []byte
		err := tx.QueryRowContext(ctx, `SELECT payload FROM source_units WHERE source_id=? AND run_key=? AND unit_key=? AND signature=?`,
			sourceID, p.run, b.key, b.signature).Scan(&compressed)
		if err != nil {
			return err
		}
		raw, err := decoder.DecodeAll(compressed, nil)
		if err != nil {
			return err
		}
		var payload sourcePayload
		if err := gob.NewDecoder(bytes.NewReader(raw)).Decode(&payload); err != nil {
			return err
		}
		for i, project := range payload.Projects {
			if obs, ok := names[project.ProjectID]; ok {
				payload.Projects[i].ProjectName = obs.Name
			}
		}
		for i, session := range payload.Sessions {
			if obs, ok := names[session.ProjectID]; ok {
				payload.Sessions[i].ProjectName = obs.Name
			}
		}
		if err := insertPayload(ctx, tx, sourceID, payload); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE source_units SET payload=NULL WHERE source_id=? AND unit_key=?`, sourceID, b.key); err != nil {
			return err
		}
		// These are processed inputs, including resumed batches. The final
		// report uses the resulting index after SQLite resolves repeated IDs.
		writing.Done += int64(len(payload.Messages))
		writing.Requests += payload.requestCount()
		writing.Tools += len(payload.Tools)
		p.progress(writing)
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM source_units WHERE source_id=? AND run_key<>? AND payload IS NOT NULL`, sourceID, journalRun)
	return err
}
