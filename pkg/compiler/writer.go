package compiler

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/BawNer/welsip/pkg/plugin"
)

// WriteStats summarizes incremental disk writes.
type WriteStats struct {
	Written   int
	Unchanged int
	Removed   int
}

const maxFmtHashCacheEntries = 8192

var (
	fmtHashMu    sync.RWMutex
	fmtHashCache = make(map[[32]byte][32]byte, 256)
)

func lookupFmtHash(rawHash [32]byte) ([32]byte, bool) {
	fmtHashMu.RLock()
	h, ok := fmtHashCache[rawHash]
	fmtHashMu.RUnlock()
	return h, ok
}

func storeFmtHash(rawHash, formattedHash [32]byte) {
	fmtHashMu.Lock()
	if len(fmtHashCache) >= maxFmtHashCacheEntries {
		clear(fmtHashCache)
	}
	fmtHashCache[rawHash] = formattedHash
	fmtHashMu.Unlock()
}

// WriteFiles formats Go files, preserves mtime for unchanged files via SHA-256 comparison,
// and cleans stale files inside outDir.
func WriteFiles(projectDir, outDir string, files []plugin.GeneratedFile) (WriteStats, error) {
	var stats WriteStats
	expected := make(map[string]struct{}, len(files))

	type fileWork struct {
		file          plugin.GeneratedFile
		rel           string
		abs           string
		rawBytes      []byte
		rawHash       [32]byte
		existingBytes []byte
		hasExisting   bool
		existingHash  [32]byte
		formatted     []byte
		fmtErr        error
		skipFormat    bool
	}

	items := make([]fileWork, len(files))
	var pending []int

	for i, f := range files {
		rel := filepath.ToSlash(filepath.Clean(f.RelPath))
		abs := filepath.Join(projectDir, filepath.FromSlash(rel))
		expected[abs] = struct{}{}

		raw := []byte(f.Content)
		w := fileWork{
			file:     f,
			rel:      rel,
			abs:      abs,
			rawBytes: raw,
		}
		if existing, err := os.ReadFile(abs); err == nil {
			w.existingBytes = existing
			w.hasExisting = true
			w.existingHash = sha256.Sum256(existing)
		}

		if f.IsGo {
			w.rawHash = sha256.Sum256(raw)
			if w.hasExisting {
				if cachedFmtHash, ok := lookupFmtHash(w.rawHash); ok && cachedFmtHash == w.existingHash {
					w.skipFormat = true
				}
			}
			if !w.skipFormat {
				pending = append(pending, i)
			}
		} else {
			w.formatted = raw
		}

		items[i] = w
	}

	if len(pending) > 4 {
		workers := runtime.GOMAXPROCS(0)
		if workers < 1 {
			workers = 1
		}
		if workers > len(pending) {
			workers = len(pending)
		}
		jobs := make(chan int, len(pending))
		for _, idx := range pending {
			jobs <- idx
		}
		close(jobs)

		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for idx := range jobs {
					formatted, err := formatSourceIdempotent(items[idx].rawBytes)
					if err != nil {
						items[idx].fmtErr = err
						continue
					}
					items[idx].formatted = formatted
					storeFmtHash(items[idx].rawHash, sha256.Sum256(formatted))
				}
			}()
		}
		wg.Wait()
	} else {
		for _, idx := range pending {
			formatted, err := formatSourceIdempotent(items[idx].rawBytes)
			if err != nil {
				items[idx].fmtErr = err
				break
			}
			items[idx].formatted = formatted
			storeFmtHash(items[idx].rawHash, sha256.Sum256(formatted))
		}
	}

	for i := range items {
		it := &items[i]
		if it.fmtErr != nil {
			return stats, fmt.Errorf("format %s: %w\n--- source ---\n%s", it.rel, it.fmtErr, it.file.Content)
		}
		if it.skipFormat {
			stats.Unchanged++
			continue
		}
		if it.hasExisting && it.existingHash == sha256.Sum256(it.formatted) {
			stats.Unchanged++
			continue
		}

		if err := os.MkdirAll(filepath.Dir(it.abs), 0o755); err != nil {
			return stats, fmt.Errorf("mkdir %s: %w", filepath.Dir(it.abs), err)
		}
		if err := os.WriteFile(it.abs, it.formatted, 0o644); err != nil {
			return stats, fmt.Errorf("write %s: %w", it.abs, err)
		}
		stats.Written++
	}

	// Remove stale files under outDir that are no longer generated.
	genRoot := filepath.Join(projectDir, filepath.FromSlash(outDir))
	if _, err := os.Stat(genRoot); err == nil {
		_ = filepath.WalkDir(genRoot, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if _, ok := expected[p]; !ok {
				if remErr := os.Remove(p); remErr == nil {
					stats.Removed++
				}
			}
			return nil
		})
		// Clean empty directories bottom-up
		cleanEmptyDirs(genRoot)
	}

	return stats, nil
}

// formatSourceIdempotent runs go/format.Source once when no //line directive is present,
// or until reaching a fixed point when //line + comment reordering can occur.
func formatSourceIdempotent(src []byte) ([]byte, error) {
	cur, err := format.Source(src)
	if err != nil {
		return nil, err
	}
	if !bytes.Contains(src, []byte("//line ")) {
		return cur, nil
	}
	for range 3 {
		next, err := format.Source(cur)
		if err != nil {
			return nil, err
		}
		if bytes.Equal(next, cur) {
			return next, nil
		}
		cur = next
	}
	return cur, nil
}

func cleanEmptyDirs(root string) {
	var dirs []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && p != root {
			dirs = append(dirs, p)
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- {
		entries, err := os.ReadDir(dirs[i])
		if err == nil && len(entries) == 0 && !strings.HasSuffix(dirs[i], ".wsp") {
			_ = os.Remove(dirs[i])
		}
	}
}
