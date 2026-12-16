package lsp

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceDefinitionReferencesAndRename(t *testing.T) {
	t.Setenv("GWAN_LS_DISABLE_GOPLS", "1")
	root := t.TempDir()

	domainPath := filepath.Join(root, "domain", "order.gwan")
	createPath := filepath.Join(root, "features", "orders", "create.gwan")
	getPath := filepath.Join(root, "features", "orders", "get.gwan")

	writeWSFile(t, domainPath, `<entity name="Order">
  ID string
</entity>

<errors>
  ErrOrderNotFound = "order not found" @http(404)
</errors>
`)
	createContent := `<store port="OrdersRepo" entity="domain.Order" key="ID" />

<usecase>
  orders := inject[ports.OrdersRepo]()
  async func Execute(in Input) (Output, error) {
    _ = orders
    return Output{}, nil
  }
</usecase>
`
	writeWSFile(t, createPath, createContent)
	writeWSFile(t, getPath, `<usecase>
  orders := inject[ports.OrdersRepo]()
  async func Execute(in Input) (Output, error) {
    _ = domain.ErrOrderNotFound
    return Output{}, nil
  }
</usecase>
`)

	clientInR, serverOutW := io.Pipe()
	serverInR, clientOutW := io.Pipe()
	srv := NewServer(serverInR, serverOutW)
	done := make(chan error, 1)
	go func() { done <- srv.Serve() }()

	reader := bufio.NewReader(clientInR)
	send := func(v any) {
		if err := writeMessage(clientOutW, v); err != nil {
			t.Fatal(err)
		}
	}
	recv := func() map[string]any {
		raw, err := readMessage(reader)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		return m
	}

	rootURI := pathToURI(root)
	createURI := pathToURI(createPath)

	send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"rootUri": rootURI}})
	initResp := recv()
	caps := initResp["result"].(map[string]any)["capabilities"].(map[string]any)
	if caps["definitionProvider"] != true || caps["referencesProvider"] != true || caps["renameProvider"] != true {
		t.Fatalf("expected cross-file capabilities enabled, got %v", caps)
	}

	send(map[string]any{
		"jsonrpc": "2.0",
		"method":  "textDocument/didOpen",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": createURI, "text": createContent},
		},
	})
	_ = recv() // diagnostics

	// 1. Go-to-definition from `domain.Order` in create.gwan -> domain/order.gwan
	colOrder := strings.Index(strings.Split(createContent, "\n")[0], "domain.Order") + len("domain.")
	send(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "textDocument/definition",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": createURI},
			"position":     Position{Line: 0, Character: colOrder},
		},
	})
	defResp := recv()
	locs := defResp["result"].([]any)
	if len(locs) == 0 || !strings.HasSuffix(locs[0].(map[string]any)["uri"].(string), "domain/order.gwan") {
		t.Fatalf("expected definition in domain/order.gwan, got %v", defResp)
	}

	// 2. Find references for `OrdersRepo` (line 3 in create.gwan) across create.gwan & get.gwan
	colRepo := strings.Index(strings.Split(createContent, "\n")[3], "OrdersRepo")
	send(map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "textDocument/references",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": createURI},
			"position":     Position{Line: 3, Character: colRepo},
		},
	})
	refResp := recv()
	refs := refResp["result"].([]any)
	if len(refs) < 3 {
		t.Fatalf("expected at least 3 references across create.gwan & get.gwan, got %d (%v)", len(refs), refs)
	}

	// 3. Rename `OrdersRepo` -> `OrdersStore`
	send(map[string]any{
		"jsonrpc": "2.0",
		"id":      4,
		"method":  "textDocument/rename",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": createURI},
			"position":     Position{Line: 3, Character: colRepo},
			"newName":      "OrdersStore",
		},
	})
	renResp := recv()
	changes := renResp["result"].(map[string]any)["changes"].(map[string]any)
	if len(changes) != 2 {
		t.Fatalf("expected edits in 2 files (create.gwan & get.gwan), got %v", changes)
	}

	send(map[string]any{"jsonrpc": "2.0", "id": 5, "method": "shutdown"})
	_ = recv()
	send(map[string]any{"jsonrpc": "2.0", "method": "exit"})
	_ = clientOutW.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func writeWSFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
