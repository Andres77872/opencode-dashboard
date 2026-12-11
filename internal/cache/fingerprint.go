package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"opencode-dashboard/internal/config"
	"opencode-dashboard/internal/source"
)

const (
	fingerprintFormatVersion = "fp1"
	pricingTagPrefix         = fingerprintFormatVersion + ":pricing="
	fingerprintDataSeparator = ":data="
)

type piSessionDirProvider interface {
	SessionDir() string
}

func sourceFingerprintFor(ctx context.Context, src source.Source, info source.SourceInfo) (string, error) {
	if info.ID == source.SourcePi {
		if provider, ok := src.(piSessionDirProvider); ok {
			if sessionDir := strings.TrimSpace(provider.SessionDir()); sessionDir != "" {
				return sourceFingerprintWithSessionDir(ctx, info, sessionDir)
			}
		}
	}
	return sourceFingerprint(ctx, info)
}

func sourceFingerprint(ctx context.Context, info source.SourceInfo) (string, error) {
	return sourceFingerprintWithSessionDir(ctx, info, "")
}

func sourceFingerprintWithSessionDir(ctx context.Context, info source.SourceInfo, explicitPiSessionDir string) (string, error) {
	h := sha256.New()
	fmt.Fprintf(h, "v=%d\nid=%s\nkind=%s\npath=%s\npricing_snapshot=%s\n", dataVersion, info.ID, info.Kind, info.Path, info.CostPolicy.PricingSnapshotID)

	switch info.ID {
	case source.SourceOpenCode:
		if err := hashFileStat(h, info.Path, info.Path); err != nil {
			return "", err
		}
		if err := hashFileIfExists(h, info.Path, info.Path+"-wal"); err != nil {
			return "", err
		}
		if err := hashFileIfExists(h, info.Path, info.Path+"-shm"); err != nil {
			return "", err
		}
	case source.SourceClaudeCode:
		if err := hashClaudeFiles(ctx, h, info.Path); err != nil {
			return "", err
		}
	case source.SourceCodex:
		if err := hashCodexFiles(ctx, h, info.Path); err != nil {
			return "", err
		}
	case source.SourceKimiCode:
		if err := hashKimiFiles(ctx, h, info.Path); err != nil {
			return "", err
		}
	case source.SourceQwenCode:
		if err := hashQwenFiles(ctx, h, info.Path); err != nil {
			return "", err
		}
	case source.SourceAntigravity:
		for _, name := range []string{"conversation_summaries.db", "conversation_summaries.db-wal"} {
			if err := hashFileIfExists(h, info.Path, filepath.Join(info.Path, name)); err != nil {
				return "", err
			}
		}
		if err := hashWalk(ctx, h, filepath.Join(info.Path, "conversations"), func(path string, d os.DirEntry) (bool, error) {
			if d.IsDir() {
				return false, nil
			}
			return strings.HasSuffix(d.Name(), ".db") || strings.HasSuffix(d.Name(), ".db-wal"), nil
		}); err != nil {
			return "", err
		}
	case source.SourcePi:
		if err := hashPiFiles(ctx, h, info.Path, explicitPiSessionDir); err != nil {
			return "", err
		}
	default:
		fmt.Fprintf(h, "diagnostics=%d:%d\n", info.Diagnostics.ScannedFiles, info.Diagnostics.MalformedLines)
	}
	return tagFingerprint(hex.EncodeToString(h.Sum(nil)), rebuildIdentity(info)), nil
}

func fallbackFingerprint(info source.SourceInfo) string {
	h := sha256.New()
	fmt.Fprintf(h, "v=%d\nid=%s\nkind=%s\npath=%s\npricing_snapshot=%s\navailable=%v\nfiles=%d\nmalformed=%d\nunsupported=%d\n",
		dataVersion, info.ID, info.Kind, info.Path, info.CostPolicy.PricingSnapshotID, info.Available, info.Diagnostics.ScannedFiles, info.Diagnostics.MalformedLines, info.Diagnostics.UnsupportedEvents)
	return tagFingerprint(hex.EncodeToString(h.Sum(nil)), rebuildIdentity(info))
}

// rebuildIdentity is the part of a source's identity whose change invalidates
// every consolidated row, encoded in the fingerprint's pricing tag: the
// pricing catalog (historical costs must be recomputed) and the data layout
// (rows consolidated from another layout cannot be assumed complete, e.g. an
// OpenCode 1.x cache after OpenCode 2 took over the database). An empty layout
// contributes nothing, so fingerprints written before layouts existed still
// match.
func rebuildIdentity(info source.SourceInfo) string {
	if info.DataLayout == "" {
		return info.CostPolicy.PricingSnapshotID
	}
	return info.CostPolicy.PricingSnapshotID + "\x00layout=" + info.DataLayout
}

// rebuildReason explains a rebuild-identity change. The fingerprint keeps only
// a digest, so a source without a pricing catalog can only have changed
// layout, and one without a layout only its catalog.
func rebuildReason(info source.SourceInfo) string {
	switch {
	case info.CostPolicy.PricingSnapshotID == "":
		return layoutChangeReason
	case info.DataLayout == "":
		return pricingSnapshotChangeReason
	default:
		return "pricing catalog or source data layout changed; full historical rebuild required"
	}
}

// tagFingerprint keeps the content digest opaque while making the pricing
// catalog identity independently comparable. A plain fingerprint mismatch can
// be handled incrementally, but a pricing mismatch requires all historical
// rows to be re-collected so their persisted costs are recomputed.
func tagFingerprint(dataDigest, pricingSnapshotID string) string {
	pricingDigest := sha256.Sum256([]byte(pricingSnapshotID))
	return pricingTagPrefix + hex.EncodeToString(pricingDigest[:]) + fingerprintDataSeparator + dataDigest
}

// fingerprintPricingIdentity returns the fixed-width digest of the pricing
// snapshot encoded in a tagged fingerprint. False identifies legacy/invalid
// fingerprints, which callers handle conservatively for priced sources.
func fingerprintPricingIdentity(fingerprint string) (string, bool) {
	if !strings.HasPrefix(fingerprint, pricingTagPrefix) {
		return "", false
	}
	rest := strings.TrimPrefix(fingerprint, pricingTagPrefix)
	separator := strings.Index(rest, fingerprintDataSeparator)
	if separator < 0 {
		return "", false
	}
	pricingDigest := rest[:separator]
	dataDigest := rest[separator+len(fingerprintDataSeparator):]
	if len(pricingDigest) != sha256.Size*2 || len(dataDigest) != sha256.Size*2 {
		return "", false
	}
	if _, err := hex.DecodeString(pricingDigest); err != nil {
		return "", false
	}
	if _, err := hex.DecodeString(dataDigest); err != nil {
		return "", false
	}
	return pricingDigest, true
}

func pricingIdentityChanged(cachedFingerprint, currentFingerprint, currentSnapshotID string) bool {
	currentIdentity, currentTagged := fingerprintPricingIdentity(currentFingerprint)
	if !currentTagged {
		return false
	}
	cachedIdentity, cachedTagged := fingerprintPricingIdentity(cachedFingerprint)
	if cachedTagged {
		return cachedIdentity != currentIdentity
	}
	// Existing databases may contain the pre-tag opaque hash. If this source
	// has a pricing catalog, its historical rows cannot safely be assumed to
	// use the current catalog, so upgrade it with one full rebuild.
	return currentSnapshotID != ""
}

type hashWriter interface {
	Write([]byte) (int, error)
}

func hashFileStat(h hashWriter, root, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		rel = path
	}
	fmt.Fprintf(h, "file=%s size=%d mtime=%d\n", filepath.ToSlash(rel), info.Size(), info.ModTime().UTC().UnixNano())
	return nil
}

func hashFileIfExists(h hashWriter, root, path string) error {
	if err := hashFileStat(h, root, path); err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		fmt.Fprintf(h, "missing=%s\n", filepath.ToSlash(path))
	}
	return nil
}

func hashClaudeFiles(ctx context.Context, h hashWriter, home string) error {
	root := filepath.Join(home, "projects")
	return hashWalk(ctx, h, root, func(path string, d os.DirEntry) (bool, error) {
		if d.IsDir() {
			switch d.Name() {
			case "tool-results", "debug":
				return false, filepath.SkipDir
			}
			return false, nil
		}
		return strings.EqualFold(filepath.Ext(d.Name()), ".jsonl"), nil
	})
}

func hashCodexFiles(ctx context.Context, h hashWriter, home string) error {
	root := filepath.Join(home, "sessions")
	return hashWalk(ctx, h, root, func(path string, d os.DirEntry) (bool, error) {
		if d.IsDir() {
			switch strings.ToLower(d.Name()) {
			case ".tmp", "tmp", "cache", "skills", "plugins", "plugin", "logs", "pets":
				return false, filepath.SkipDir
			}
			return false, nil
		}
		// Codex compresses idle rollouts in place to .jsonl.zst; the codex
		// source reads both forms, so both feed the fingerprint.
		name := strings.ToLower(d.Name())
		return strings.HasPrefix(name, "rollout-") && (strings.HasSuffix(name, ".jsonl") || strings.HasSuffix(name, ".jsonl.zst")), nil
	})
}

func hashKimiFiles(ctx context.Context, h hashWriter, home string) error {
	root := filepath.Join(home, "sessions")
	if err := hashWalk(ctx, h, root, func(path string, d os.DirEntry) (bool, error) {
		if d.IsDir() {
			switch strings.ToLower(d.Name()) {
			case "logs", "plans", "media", "images":
				return false, filepath.SkipDir
			}
			return false, nil
		}
		switch d.Name() {
		case "state.json":
			// v2 session ids are not required to retain v1's session_ prefix.
			// Any state document under the sessions tree can affect metadata,
			// agent topology, or workspace attribution.
			return true, nil
		case "wire.jsonl":
			// Main, foreground/background, nested, and independent agents are
			// all additive. Root wires are also meaningful as a fallback or a
			// legacy-layout diagnostic, so retain every wire under a session.
			return true, nil
		case "session_index.jsonl":
			return true, nil
		default:
			return false, nil
		}
	}); err != nil {
		return err
	}
	// Current Kimi releases keep the workspace/session read model at the home
	// root. It can recover cwd when state metadata does not carry one.
	return hashFileIfExists(h, home, filepath.Join(home, "session_index.jsonl"))
}

func hashQwenFiles(ctx context.Context, h hashWriter, home string) error {
	// Qwen Code analytics data spans chat transcripts, the monthly token-usage
	// logs, and the per-session usage record file.
	chatsRoot := filepath.Join(home, "projects")
	if err := hashWalk(ctx, h, chatsRoot, func(path string, d os.DirEntry) (bool, error) {
		if d.IsDir() {
			switch strings.ToLower(d.Name()) {
			case "memory", "tool-results":
				return false, filepath.SkipDir
			}
			return false, nil
		}
		name := d.Name()
		if !strings.EqualFold(filepath.Ext(name), ".jsonl") || strings.HasSuffix(name, ".runtime.json") {
			return false, nil
		}
		return filepath.Base(filepath.Dir(path)) == "chats", nil
	}); err != nil {
		return err
	}
	usageRoot := filepath.Join(home, "usage")
	if err := hashWalk(ctx, h, usageRoot, func(path string, d os.DirEntry) (bool, error) {
		if d.IsDir() {
			return false, nil
		}
		name := d.Name()
		return strings.HasPrefix(name, "token-usage-") && strings.EqualFold(filepath.Ext(name), ".jsonl"), nil
	}); err != nil {
		return err
	}
	return hashFileIfExists(h, home, filepath.Join(home, "usage_record.jsonl"))
}

func hashPiFiles(ctx context.Context, h hashWriter, home, explicitSessionDir string) error {
	// Include settings.json so changes to sessionDir invalidate the fingerprint.
	// auth.json is deliberately never statted or hashed.
	if err := hashFileIfExists(h, home, filepath.Join(home, "settings.json")); err != nil {
		return err
	}
	sessionRoot := strings.TrimSpace(explicitSessionDir)
	if sessionRoot == "" {
		sessionRoot = config.ResolvePiSessionDir(home, "").Path
	}
	fmt.Fprintf(h, "pi_session_dir=%s\n", filepath.ToSlash(filepath.Clean(sessionRoot)))
	return hashWalk(ctx, h, sessionRoot, func(path string, d os.DirEntry) (bool, error) {
		if d.IsDir() {
			switch strings.ToLower(d.Name()) {
			case ".tmp", "tmp", "cache":
				return false, filepath.SkipDir
			}
			return false, nil
		}
		return strings.EqualFold(filepath.Ext(d.Name()), ".jsonl"), nil
	})
}

func hashWalk(ctx context.Context, h hashWriter, root string, include func(string, os.DirEntry) (bool, error)) error {
	files := make([]string, 0)
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			if os.IsNotExist(err) || os.IsPermission(err) {
				return nil
			}
			return err
		}
		ok, err := include(path, d)
		if err != nil {
			return err
		}
		if ok {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(files)
	for _, path := range files {
		if err := hashFileStat(h, root, path); err != nil {
			if os.IsNotExist(err) || os.IsPermission(err) {
				continue
			}
			return err
		}
	}
	fmt.Fprintf(h, "files=%d\n", len(files))
	return nil
}
