package dev

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type fileSig struct {
	modTime int64
	size    int64
}

// Watch polls domain/, components/, features/, and welsip.json and emits an event on changes,
// debounced by debounceDuration (default 150ms).
func Watch(ctx context.Context, projectDir string, debounceDuration time.Duration, onChange func([]string)) {
	if debounceDuration <= 0 {
		debounceDuration = 150 * time.Millisecond
	}
	prev := snapshot(projectDir)

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	var debounceTimer *time.Timer
	var timerCh <-chan time.Time
	var pending []string

	for {
		select {
		case <-ctx.Done():
			if debounceTimer != nil {
				debounceTimer.Stop()
			}
			return
		case <-ticker.C:
			curr := snapshot(projectDir)
			changed := diffSnapshots(prev, curr)
			if len(changed) > 0 {
				prev = curr
				pending = append(pending, changed...)
				if debounceTimer == nil {
					debounceTimer = time.NewTimer(debounceDuration)
					timerCh = debounceTimer.C
				} else {
					debounceTimer.Reset(debounceDuration)
				}
			}
		case <-timerCh:
			uniq := dedupe(pending)
			pending = nil
			debounceTimer = nil
			timerCh = nil
			if len(uniq) > 0 {
				onChange(uniq)
			}
		}
	}
}

func snapshot(projectDir string) map[string]fileSig {
	out := make(map[string]fileSig)

	cfgPath := filepath.Join(projectDir, "welsip.json")
	if info, err := os.Stat(cfgPath); err == nil {
		out["welsip.json"] = fileSig{modTime: info.ModTime().UnixNano(), size: info.Size()}
	}

	for _, sub := range []string{"domain", "components", "features"} {
		root := filepath.Join(projectDir, sub)
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".wsp") {
				return nil
			}
			info, statErr := d.Info()
			if statErr != nil {
				return nil
			}
			rel, _ := filepath.Rel(projectDir, p)
			out[filepath.ToSlash(rel)] = fileSig{
				modTime: info.ModTime().UnixNano(),
				size:    info.Size(),
			}
			return nil
		})
	}
	return out
}

func diffSnapshots(prev, curr map[string]fileSig) []string {
	var changed []string
	for k, v := range curr {
		if pv, ok := prev[k]; !ok || pv != v {
			changed = append(changed, k)
		}
	}
	for k := range prev {
		if _, ok := curr[k]; !ok {
			changed = append(changed, k)
		}
	}
	return changed
}

func dedupe(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	var out []string
	for _, s := range in {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}
