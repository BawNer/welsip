package welsiprt

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Migration represents a single SQL migration file loaded from disk.
type Migration struct {
	Version string
	Name    string
	SQL     string
}

// MigrationStatus describes whether a migration has been applied.
type MigrationStatus struct {
	Version   string
	Name      string
	Applied   bool
	AppliedAt string
}

// LoadMigrationsFromDir reads sorted *.sql files from dir.
func LoadMigrationsFromDir(dir string) ([]Migration, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read migrations dir %s: %w", dir, err)
	}

	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)

	var out []Migration
	for _, name := range files {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, fmt.Errorf("read migration %s: %w", name, err)
		}
		base := strings.TrimSuffix(name, ".sql")
		ver := base
		label := base
		if idx := strings.IndexByte(base, '_'); idx > 0 {
			ver = base[:idx]
			label = base[idx+1:]
		}
		out = append(out, Migration{
			Version: ver,
			Name:    label,
			SQL:     string(raw),
		})
	}
	return out, nil
}

// Migrator tracks and applies SQL migrations using database/sql.
type Migrator struct {
	DB *sql.DB
}

// EnsureTable creates the welsip_migrations tracking table if it does not exist.
func (m *Migrator) EnsureTable(ctx context.Context) error {
	if m.DB == nil {
		return fmt.Errorf("migrator: nil *sql.DB")
	}
	_, err := m.DB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS welsip_migrations (
		version TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		applied_at TEXT NOT NULL
	)`)
	return err
}

// Applied returns a map of already-applied migration versions -> applied_at timestamp.
func (m *Migrator) Applied(ctx context.Context) (map[string]string, error) {
	if err := m.EnsureTable(ctx); err != nil {
		return nil, err
	}
	rows, err := m.DB.QueryContext(ctx, `SELECT version, applied_at FROM welsip_migrations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	applied := make(map[string]string)
	for rows.Next() {
		var ver, ts string
		if err := rows.Scan(&ver, &ts); err != nil {
			return nil, err
		}
		applied[ver] = ts
	}
	return applied, rows.Err()
}

// Status reports applied/pending status for each migration.
func (m *Migrator) Status(ctx context.Context, migrations []Migration) ([]MigrationStatus, error) {
	applied, err := m.Applied(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]MigrationStatus, 0, len(migrations))
	for _, mig := range migrations {
		ts, ok := applied[mig.Version]
		out = append(out, MigrationStatus{
			Version:   mig.Version,
			Name:      mig.Name,
			Applied:   ok,
			AppliedAt: ts,
		})
	}
	return out, nil
}

// Up applies all pending migrations inside individual transactions and returns applied versions.
func (m *Migrator) Up(ctx context.Context, migrations []Migration) ([]string, error) {
	applied, err := m.Applied(ctx)
	if err != nil {
		return nil, err
	}
	var executed []string
	for _, mig := range migrations {
		if _, done := applied[mig.Version]; done {
			continue
		}
		tx, err := m.DB.BeginTx(ctx, nil)
		if err != nil {
			return executed, fmt.Errorf("begin migration %s: %w", mig.Version, err)
		}
		if strings.TrimSpace(mig.SQL) != "" {
			if _, err := tx.ExecContext(ctx, mig.SQL); err != nil {
				_ = tx.Rollback()
				return executed, fmt.Errorf("exec migration %s: %w", mig.Version, err)
			}
		}
		now := time.Now().UTC().Format(time.RFC3339)
		if _, err := tx.ExecContext(ctx, `INSERT INTO welsip_migrations (version, name, applied_at) VALUES ($1, $2, $3)`, mig.Version, mig.Name, now); err != nil {
			_ = tx.Rollback()
			return executed, fmt.Errorf("record migration %s: %w", mig.Version, err)
		}
		if err := tx.Commit(); err != nil {
			return executed, fmt.Errorf("commit migration %s: %w", mig.Version, err)
		}
		executed = append(executed, mig.Version)
	}
	return executed, nil
}
