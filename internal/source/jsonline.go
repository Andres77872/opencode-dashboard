package source

import (
	"encoding/json"
	"strings"

	fastjson "github.com/goccy/go-json"
)

// DecodeRecord keeps the legacy decoder for unusually large transcript
// lines. On real Codex rollouts the streaming fast decoder spent tens of
// seconds growing buffers for a single 90 MB record. Preserve UseNumber,
// and let the standard reader decide whether a failed parse is malformed.
func DecodeRecord(line string, fastLineLimit int) (map[string]any, error) {
	var raw map[string]any
	if len(line) <= fastLineLimit {
		d := fastjson.NewDecoder(strings.NewReader(line))
		d.UseNumber()
		if err := d.Decode(&raw); err == nil {
			return raw, nil
		}
		raw = nil
	}
	d := json.NewDecoder(strings.NewReader(line))
	d.UseNumber()
	err := d.Decode(&raw)
	return raw, err
}
