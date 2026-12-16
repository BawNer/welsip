package compiler

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestV111DefaultPureGoEdition(t *testing.T) {
	tmp := t.TempDir()
	writeTestFile(t, filepath.Join(tmp, "welsip.json"), `{"module": "puredefault"}`)
	cfg, err := LoadConfig(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Edition != "pure-go" {
		t.Fatalf("default Edition = %q, want \"pure-go\"", cfg.Edition)
	}
	opts, err := cfg.ResolveSugarOptions()
	if err != nil {
		t.Fatal(err)
	}
	if opts.TryOp || opts.Async || opts.Arrow || opts.Nullish || opts.ImplicitCtx || opts.Mapper {
		t.Fatalf("expected all sugar disabled for default pure-go, got %+v", opts)
	}
}

func TestV111NestedComponentTxSQLiteSemantics(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	writeTestFile(t, filepath.Join(tmp, "go.mod"), "module v111txapp\n\ngo 1.24\n\nrequire github.com/BawNer/welsip v0.0.0\n\nreplace github.com/BawNer/welsip => "+filepath.ToSlash(repoRoot)+"\n")

	// Intentionally omit "edition" to prove "pure-go" is default.
	writeTestFile(t, filepath.Join(tmp, "welsip.json"), `{
  "module": "v111txapp",
  "plugins": ["httpstd", "sqlstore"],
  "lint": {
    "disable": ["missing-test", "unused-inject"]
  }
}`)

	// <sql> port inside nested component + component hierarchy (Feature @tx -> CompA @tx -> CompB @tx)
	writeTestFile(t, filepath.Join(tmp, "components/ledger/step_b.wsp"), `
<sql port="LedgerRepo">
  -- name: RecordEntry(id string, amount int) error
  INSERT INTO ledger_entries (id, amount) VALUES ($1, $2);
</sql>

<contract>
  input {
    ID        string
    Amount    int
    ShouldErr bool
    DoPanic   bool
  }
  output {
    Recorded string
  }
</contract>

<usecase>
  repo := inject[ports.LedgerRepo]()
  bus  := inject[welsiprt.EventBus]()

  @tx
  func Execute(ctx context.Context, in Input) (Output, error) {
    if in.DoPanic {
      panic("boom inside nested @tx component")
    }
    if err := repo.RecordEntry(ctx, in.ID, in.Amount); err != nil {
      return Output{}, err
    }
    _ = welsiprt.AfterCommit(ctx, func(txCtx context.Context) error {
      return bus.Publish(txCtx, "entry:"+in.ID, nil)
    })
    if in.ShouldErr {
      return Output{}, errors.New("abort step B")
    }
    return Output{Recorded: in.ID}, nil
  }
</usecase>
`)

	writeTestFile(t, filepath.Join(tmp, "components/ledger/step_a.wsp"), `
<contract>
  input {
    Prefix    string
    FailB     bool
    PanicB    bool
  }
  output {
    Done bool
  }
</contract>

<usecase>
  repo  := inject[ports.LedgerRepo]()
  bus   := inject[welsiprt.EventBus]()
  stepB := inject[ports.LedgerStepBComponent]()

  @tx
  func Execute(ctx context.Context, in Input) (Output, error) {
    aID := in.Prefix + "-A"
    if err := repo.RecordEntry(ctx, aID, 100); err != nil {
      return Output{}, err
    }
    _ = welsiprt.AfterCommit(ctx, func(txCtx context.Context) error {
      return bus.Publish(txCtx, "entry:"+aID, nil)
    })

    _, errB := stepB.Execute(ctx, ports.LedgerStepBInput{
      ID:        in.Prefix + "-B",
      Amount:    50,
      ShouldErr: in.FailB,
      DoPanic:   in.PanicB,
    })
    if errB != nil && !in.FailB {
      return Output{}, errB
    }
    return Output{Done: true}, nil
  }
</usecase>
`)

	writeTestFile(t, filepath.Join(tmp, "features/ledger/apply.wsp"), `
<route method="POST" path="/ledger/apply" status="200" />
<contract>
  input {
    Prefix string
    FailB  bool
    PanicB bool
  }
  output {
    Done bool
  }
</contract>

<usecase>
  stepA := inject[ports.LedgerStepAComponent]()

  @tx
  func Execute(ctx context.Context, in Input) (Output, error) {
    res, err := stepA.Execute(ctx, ports.LedgerStepAInput{
      Prefix: in.Prefix,
      FailB:  in.FailB,
      PanicB: in.PanicB,
    })
    if err != nil {
      return Output{}, err
    }
    return Output{Done: res.Done}, nil
  }
</usecase>
`)

	if _, err := Compile(tmp); err != nil {
		t.Fatalf("Compile failed: %v", err)
	}

	writeTestFile(t, filepath.Join(tmp, "tx_sqlite_test.go"), `package main

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/BawNer/welsip/runtime/welsiprt"
	"v111txapp/internal/gen/adapters/sqlstore"
	"v111txapp/internal/gen/di"
)

type sqliteSimDB struct {
	mu         sync.Mutex
	committed  []string
	inTx       bool
	pending    []string
	savepoints map[string]int
}

func newSQLiteSimDB() *sqliteSimDB {
	return &sqliteSimDB{savepoints: map[string]int{}}
}

type simDriver struct{ sim *sqliteSimDB }

func (d simDriver) Open(_ string) (driver.Conn, error) {
	return &simConn{sim: d.sim}, nil
}

type simConn struct{ sim *sqliteSimDB }

func (c *simConn) Prepare(_ string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (c *simConn) Close() error                              { return nil }
func (c *simConn) Begin() (driver.Tx, error)                 { return c.BeginTx(context.Background(), driver.TxOptions{}) }

func (c *simConn) BeginTx(_ context.Context, _ driver.TxOptions) (driver.Tx, error) {
	c.sim.mu.Lock()
	defer c.sim.mu.Unlock()
	if c.sim.inTx {
		return nil, errors.New("SQLITE_BUSY: nested transaction attempted on second conn")
	}
	c.sim.inTx = true
	c.sim.pending = append([]string(nil), c.sim.committed...)
	c.sim.savepoints = map[string]int{}
	return &simTx{sim: c.sim}, nil
}

func (c *simConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.sim.mu.Lock()
	defer c.sim.mu.Unlock()
	q := strings.TrimSpace(query)
	switch {
	case strings.HasPrefix(q, "SAVEPOINT "):
		name := strings.TrimSpace(strings.TrimPrefix(q, "SAVEPOINT "))
		c.sim.savepoints[name] = len(c.sim.pending)
		return driver.RowsAffected(0), nil
	case strings.HasPrefix(q, "ROLLBACK TO SAVEPOINT "):
		name := strings.TrimSpace(strings.TrimPrefix(q, "ROLLBACK TO SAVEPOINT "))
		mark, ok := c.sim.savepoints[name]
		if !ok {
			return nil, fmt.Errorf("missing savepoint %s", name)
		}
		c.sim.pending = c.sim.pending[:mark]
		return driver.RowsAffected(0), nil
	case strings.HasPrefix(q, "RELEASE SAVEPOINT "):
		name := strings.TrimSpace(strings.TrimPrefix(q, "RELEASE SAVEPOINT "))
		delete(c.sim.savepoints, name)
		return driver.RowsAffected(0), nil
	case strings.HasPrefix(q, "INSERT INTO ledger_entries"):
		row := fmt.Sprintf("%v:%v", args[0].Value, args[1].Value)
		if c.sim.inTx {
			c.sim.pending = append(c.sim.pending, row)
		} else {
			c.sim.committed = append(c.sim.committed, row)
		}
		return driver.RowsAffected(1), nil
	default:
		return driver.RowsAffected(0), nil
	}
}

type simTx struct {
	sim  *sqliteSimDB
	done bool
}

func (t *simTx) Commit() error {
	t.sim.mu.Lock()
	defer t.sim.mu.Unlock()
	if t.done {
		return sql.ErrTxDone
	}
	t.done = true
	t.sim.inTx = false
	t.sim.committed = append([]string(nil), t.sim.pending...)
	t.sim.pending = nil
	t.sim.savepoints = map[string]int{}
	return nil
}

func (t *simTx) Rollback() error {
	t.sim.mu.Lock()
	defer t.sim.mu.Unlock()
	if t.done {
		return sql.ErrTxDone
	}
	t.done = true
	t.sim.inTx = false
	t.sim.pending = nil
	t.sim.savepoints = map[string]int{}
	return nil
}

func TestSQLiteNestedSavepointAndTypedNil(t *testing.T) {
	ctx := context.Background()

	// 1. Typed-nil DB safety (previously panicked in ConnFromCtx -> ExecContext)
	nilRepo := sqlstore.NewLedgerRepo(nil)
	if err := nilRepo.RecordEntry(ctx, "nil", 1); err == nil || !strings.Contains(err.Error(), "nil *sql.DB") {
		t.Fatalf("expected nil *sql.DB error without panic, got %v", err)
	}

	sim := newSQLiteSimDB()
	driverName := "welsipsqlite_sim_v111"
	sql.Register(driverName, simDriver{sim: sim})
	db, err := sql.Open(driverName, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1) // Exact SQLite single-writer pool limit

	bus := welsiprt.NewMemoryEventBus()
	var events []string
	var evMu sync.Mutex
	for _, topic := range []string{"entry:ok-A", "entry:ok-B", "entry:rec-A", "entry:rec-B", "entry:pan-A", "entry:pan-B"} {
		tp := topic
		bus.Subscribe(tp, func(_ context.Context, _ []byte) error {
			evMu.Lock()
			events = append(events, tp)
			evMu.Unlock()
			return nil
		})
	}

	txMgr := sqlstore.NewSQLTxManager(db)
	repo := sqlstore.NewLedgerRepo(db)
	app := di.BuildApp(
		di.WithTxManager(txMgr),
		di.WithLedgerRepo(repo),
		di.WithEventBus(bus),
	)
	defer func() { _ = app.Close(ctx) }()

	call := func(body string) int {
		req := httptest.NewRequest(http.MethodPost, "/ledger/apply", bytes.NewBufferString(body))
		rec := httptest.NewRecorder()
		app.Handler.ServeHTTP(rec, req)
		return rec.Code
	}

	// 2. Nested happy path: Feature @tx -> CompA @tx -> CompB @tx on MaxOpenConns=1
	if code := call("{\"prefix\":\"ok\",\"fail_b\":false,\"panic_b\":false}"); code != http.StatusOK {
		t.Fatalf("happy path status=%d, want 200 (committed=%v)", code, sim.committed)
	}
	// 3. Nested rollback in CompB recovered in CompA: ok-A, ok-B, rec-A committed; rec-B rolled back + hook truncated!
	if code := call("{\"prefix\":\"rec\",\"fail_b\":true,\"panic_b\":false}"); code != http.StatusOK {
		t.Fatalf("savepoint recover status=%d, want 200", code)
	}
	// 4. Panic inside nested CompB: RecoveryMiddleware catches panic -> SQLTxManager defers rollback -> connection freed -> zero leak
	if code := call("{\"prefix\":\"pan\",\"fail_b\":false,\"panic_b\":true}"); code != http.StatusInternalServerError {
		t.Fatalf("panic path status=%d, want 500", code)
	}
	// 5. Verify subsequent write still works cleanly on MaxOpenConns=1 (no leaked lock/conn)
	if code := call("{\"prefix\":\"after\",\"fail_b\":false,\"panic_b\":false}"); code != http.StatusOK {
		t.Fatalf("post-panic status=%d, want 200 (connection leaked?)", code)
	}

	sim.mu.Lock()
	gotRows := strings.Join(sim.committed, ",")
	inTx := sim.inTx
	sim.mu.Unlock()
	if inTx {
		t.Fatal("transaction leaked open after panic/requests")
	}
	wantRows := "ok-A:100,ok-B:50,rec-A:100,after-A:100,after-B:50"
	if gotRows != wantRows {
		t.Fatalf("committed rows = %q, want %q", gotRows, wantRows)
	}

	evMu.Lock()
	gotEv := strings.Join(events, ",")
	evMu.Unlock()
	wantEv := "entry:ok-A,entry:ok-B,entry:rec-A"
	if gotEv != wantEv {
		t.Fatalf("AfterCommit events = %q, want %q (rolled-back B/pan hooks must not fire)", gotEv, wantEv)
	}
}
`)

	cmd := exec.Command("go", "test", "-race", "-v", "./...")
	cmd.Dir = tmp
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generated sqlite nested tx tests failed: %v\n%s", err, string(out))
	}
}
