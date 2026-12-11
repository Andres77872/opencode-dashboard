package pi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/stats"
)

type piConfigFileSpec struct {
	Section string
	Name    string
}

// piConfigFiles is the strict allowlist of non-credential Pi agent-dir config
// files surfaced in Config(). auth.json, models-store.json, trust.json, and
// pi-debug.log are deliberately excluded and never opened.
var piConfigFiles = []piConfigFileSpec{
	{Section: "settings", Name: "settings.json"},
	{Section: "models", Name: "models.json"},
	{Section: "mcp", Name: "mcp.json"},
	{Section: "keybindings", Name: "keybindings.json"},
}

func (s *Source) Config(ctx context.Context) (stats.ConfigView, error) {
	if s == nil {
		return stats.ConfigView{}, source.UnavailableSourceError{ID: source.SourcePi, Reason: "Pi source is not configured"}
	}
	if err := ctx.Err(); err != nil {
		return stats.ConfigView{}, err
	}

	defaultPath := filepath.Join(s.opts.PiHome, "settings.json")
	view := stats.ConfigView{
		SourceID: piSourceID,
		Path:     defaultPath,
		Format:   stats.ConfigFormatJSON,
	}

	type foundFile struct {
		spec piConfigFileSpec
		path string
	}
	var existing []foundFile
	for _, spec := range piConfigFiles {
		candidate := filepath.Join(s.opts.PiHome, spec.Name)
		info, err := os.Stat(candidate)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return view, fmt.Errorf("access Pi %s: %w", spec.Name, err)
		}
		if info.IsDir() {
			continue
		}
		existing = append(existing, foundFile{spec: spec, path: candidate})
	}
	if len(existing) == 0 {
		return view, nil
	}

	view.Exists = true
	view.Path = existing[0].path
	if len(existing) > 1 {
		paths := make([]string, len(existing))
		for i, item := range existing {
			paths[i] = item.path
		}
		view.MergedPaths = paths
	}

	merged := make(map[string]any, len(existing))
	anyRedacted := false
	for _, item := range existing {
		if err := ctx.Err(); err != nil {
			return view, err
		}
		raw, err := os.ReadFile(item.path)
		if err != nil {
			return view, fmt.Errorf("read Pi %s: %w", item.spec.Name, err)
		}
		raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
		var parsed map[string]any
		if err := json.Unmarshal(raw, &parsed); err != nil {
			view.ParseError = item.spec.Name + ": " + sanitizeParseError(err)
			return view, nil
		}
		redacted, changed := redactConfigMap(parsed)
		anyRedacted = anyRedacted || changed
		if len(existing) == 1 && item.spec.Section == "settings" {
			merged = redacted
		} else {
			merged[item.spec.Section] = redacted
		}
	}

	view.Content = merged
	view.Redacted = anyRedacted
	if encoded, err := encodeRedactedJSON(merged); err == nil {
		view.Raw = encoded
	}
	return view, nil
}
