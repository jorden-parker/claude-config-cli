package statusline

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/jorden-parker/claude-config-cli/internal/atomicfile"
	"github.com/jorden-parker/claude-config-cli/internal/schema"
)

var limitWindows = []string{"five_hour", "seven_day"}

var limitFields = []string{"rate_5h", "reset_5h", "rate_7d", "reset_7d"}

func limitsCachePath() string {
	if dir := os.Getenv(schema.EnvCacheDir); dir != "" {
		return filepath.Join(dir, "rate-limits.json")
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "ccfg", "rate-limits.json")
}

func (c *Config) showsLimits() bool {
	for _, id := range limitFields {
		if c.Has(id) {
			return true
		}
	}
	return false
}

func withRememberedLimits(input []byte, path string, now time.Time) []byte {
	var d map[string]any
	if path == "" || json.Unmarshal(input, &d) != nil || d == nil {
		return input
	}
	live, _ := d["rate_limits"].(map[string]any)
	if live == nil {
		live = map[string]any{}
	}
	cache := readLimits(path)
	changed, filled := false, false
	for _, w := range limitWindows {
		if win, ok := live[w].(map[string]any); ok {
			if !reflect.DeepEqual(cache[w], win) {
				cache[w], changed = win, true
			}
			continue
		}
		if win := unexpired(cache[w], now); win != nil {
			live[w], filled = win, true
		}
	}
	if changed {
		writeLimits(path, cache)
	}
	if !filled {
		return input
	}
	d["rate_limits"] = live
	out, err := json.Marshal(d)
	if err != nil {
		return input
	}
	return out
}

func readLimits(path string) map[string]any {
	cache := map[string]any{}
	b, err := os.ReadFile(path)
	if err != nil {
		return cache
	}
	var stored map[string]any
	if json.Unmarshal(b, &stored) != nil || stored == nil {
		return cache
	}
	return stored
}

func writeLimits(path string, cache map[string]any) {
	b, err := json.Marshal(cache)
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0o755) != nil {
		return
	}
	_ = atomicfile.Write(path, append(b, '\n'))
}

func unexpired(win any, now time.Time) map[string]any {
	object, ok := win.(map[string]any)
	if !ok {
		return nil
	}
	if resetsAt, ok := object["resets_at"].(float64); ok && int64(resetsAt) <= now.Unix() {
		return map[string]any{"used_percentage": float64(0)}
	}
	return object
}
