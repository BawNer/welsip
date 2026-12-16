package compiler

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"strings"

	"github.com/BawNer/welsip/pkg/plugin"
)

// WriteStats summarizes incremental disk writes.
type WriteStats struct {
	Written   int
	Unchanged int
	Removed   int
}

// WriteFiles formats Go files, preserves mtime for unchanged files via SHA-256 comparison,
// and cleans stale files inside outDir.
func WriteFiles(projectDir, outDir string, files []plugin.GeneratedFile) (WriteStats, error) {
	var stats WriteStats
	expected := map[string]struct{}{}

	for _, f := range files {
		rel := filepath.ToSlash(filepath.Clean(f.RelPath))
		abs := filepath.Join(projectDir, filepath.FromSlash(rel))
		content := []byte(f.Content)

		if f.IsGo {
			formatted, err := formatSourceIdempotent(content)
			if err != nil {
				return stats, fmt.Errorf("format %s: %w\n--- source ---\n%s", rel, err, f.Content)
			}
			content = formatted
		}

		expected[abs] = struct{}{}

		if existing, err := os.ReadFile(abs); err == nil {
			if sha256.Sum256(existing) == sha256.Sum256(content) {
				stats.Unchanged++
				continue
			}
		}

		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return stats, fmt.Errorf("mkdir %s: %w", filepath.Dir(abs), err)
		}
		if err := os.WriteFile(abs, content, 0o644); err != nil {
			return stats, fmt.Errorf("write %s: %w", abs, err)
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

// formatSourceIdempotent runs go/format.Source until reaching a fixed point (handles //line + comment reordering).
func formatSourceIdempotent(src []byte) ([]byte, error) {
	cur := src
	for i := 0; i < 4; i++ {
		next, err := format.Source(cur)
		if err != nil {
			return nil, err
		}
		if i > 0 && bytes.Equal(next, cur) {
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
