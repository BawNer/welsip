package lsp

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestLSPDiagnosticsCompletionAndLifecycle(t *testing.T) {
	clientInR, serverOutW := io.Pipe()
	serverInR, clientOutW := io.Pipe()

	srv := NewServer(serverInR, serverOutW)
	done := make(chan error, 1)
	go func() {
		done <- srv.Serve()
	}()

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
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}

	// 1. Initialize
	send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{}})
	initResp := recv()
	if initResp["id"].(float64) != 1 {
		t.Fatalf("unexpected initialize response: %v", initResp)
	}

	// 2. didOpen with forbidden net/http inside <domain>
	badDoc := "<domain>\n  import \"net/http\"\n  func Bad() {}\n</domain>\n"
	send(map[string]any{
		"jsonrpc": "2.0",
		"method":  "textDocument/didOpen",
		"params": map[string]any{
			"textDocument": map[string]any{
				"uri":  "file:///tmp/order.gwan",
				"text": badDoc,
			},
		},
	})
	diagNotif := recv()
	if diagNotif["method"] != "textDocument/publishDiagnostics" {
		t.Fatalf("expected publishDiagnostics, got %v", diagNotif)
	}
	params := diagNotif["params"].(map[string]any)
	diags := params["diagnostics"].([]any)
	if len(diags) == 0 {
		t.Fatal("expected clean architecture diagnostic for net/http in <domain>")
	}
	firstMsg := diags[0].(map[string]any)["message"].(string)
	if !strings.Contains(firstMsg, "clean architecture violation") {
		t.Fatalf("unexpected diagnostic message: %q", firstMsg)
	}

	// 3. didChange with valid .gwan clears diagnostics
	goodDoc := "<route method=\"GET\" path=\"/ping\" />\n<contract>\n  input {}\n  output {}\n</contract>\n<usecase>\n  async func Execute(in Input) (Output, error) {\n    return Output{}, nil\n  }\n</usecase>\n"
	send(map[string]any{
		"jsonrpc": "2.0",
		"method":  "textDocument/didChange",
		"params": map[string]any{
			"textDocument":   map[string]any{"uri": "file:///tmp/order.gwan"},
			"contentChanges": []map[string]any{{"text": goodDoc}},
		},
	})
	diagClear := recv()
	if len(diagClear["params"].(map[string]any)["diagnostics"].([]any)) != 0 {
		t.Fatalf("expected 0 diagnostics on valid document, got %v", diagClear)
	}

	// 4. Completion on '@' line
	partialDoc := "<route method=\"GET\" path=\"/ping\" />\n<usecase>\n  @\n</usecase>\n"
	send(map[string]any{
		"jsonrpc": "2.0",
		"method":  "textDocument/didChange",
		"params": map[string]any{
			"textDocument":   map[string]any{"uri": "file:///tmp/order.gwan"},
			"contentChanges": []map[string]any{{"text": partialDoc}},
		},
	})
	_ = recv() // diagnostics for partial '@'
	send(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "textDocument/completion",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///tmp/order.gwan"},
			"position":     Position{Line: 2, Character: 3},
		},
	})
	compResp := recv()
	items := compResp["result"].(map[string]any)["items"].([]any)
	if len(items) == 0 {
		t.Fatal("expected completion items for @decorator")
	}

	// 5. Shutdown & exit
	send(map[string]any{"jsonrpc": "2.0", "id": 3, "method": "shutdown"})
	_ = recv()
	send(map[string]any{"jsonrpc": "2.0", "method": "exit"})
	_ = clientOutW.Close()

	if err := <-done; err != nil {
		t.Fatalf("Serve returned error: %v", err)
	}
}
