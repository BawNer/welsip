package lsp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
)

// GoplsClient optionally bridges virtual Go projections to a local `gopls` process
// (Volar-style), falling back cleanly when `gopls` is not installed.
type GoplsClient struct {
	cmd     *exec.Cmd
	in      io.WriteCloser
	out     *bufio.Reader
	mu      sync.Mutex
	nextID  atomic.Int64
	pending map[int64]chan ResponseMessage
	opened  map[string]int
}

// NewGoplsClient starts `gopls` if available on PATH and WELSIP_LS_DISABLE_GOPLS != "1".
func NewGoplsClient(rootURI string) *GoplsClient {
	if os.Getenv("WELSIP_LS_DISABLE_GOPLS") == "1" {
		return nil
	}
	path, err := exec.LookPath("gopls")
	if err != nil {
		return nil
	}
	cmd := exec.Command(path, "serve")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil
	}
	if err := cmd.Start(); err != nil {
		return nil
	}

	c := &GoplsClient{
		cmd:     cmd,
		in:      stdin,
		out:     bufio.NewReader(stdout),
		pending: make(map[int64]chan ResponseMessage),
		opened:  make(map[string]int),
	}
	go c.readLoop()

	if _, err := c.call("initialize", map[string]any{
		"processId":    os.Getpid(),
		"rootUri":      rootURI,
		"capabilities": map[string]any{},
	}); err != nil {
		c.Close()
		return nil
	}
	_ = c.notify("initialized", map[string]any{})
	return c
}

// SyncVirtual sends the projected virtual Go buffer to gopls.
func (c *GoplsClient) SyncVirtual(welsipURI string, vdoc *VirtualDoc) {
	if c == nil || vdoc == nil {
		return
	}
	virtURI := welsipURI + ".virtual.go"
	c.mu.Lock()
	ver := c.opened[virtURI] + 1
	c.opened[virtURI] = ver
	c.mu.Unlock()

	if ver == 1 {
		_ = c.notify("textDocument/didOpen", map[string]any{
			"textDocument": map[string]any{
				"uri":        virtURI,
				"languageId": "go",
				"version":    ver,
				"text":       vdoc.GoCode,
			},
		})
		return
	}
	_ = c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": virtURI, "version": ver},
		"contentChanges": []map[string]any{{"text": vdoc.GoCode}},
	})
}

// Hover queries gopls at the mapped virtual Go line and returns a Hover if available.
func (c *GoplsClient) Hover(welsipURI string, welsipLine, col int, vdoc *VirtualDoc) *Hover {
	if c == nil || vdoc == nil {
		return nil
	}
	goLine := vdoc.MapWelsipLineToGo(welsipLine)
	resp, err := c.call("textDocument/hover", map[string]any{
		"textDocument": map[string]any{"uri": welsipURI + ".virtual.go"},
		"position":     Position{Line: goLine, Character: col},
	})
	if err != nil || resp.Result == nil {
		return nil
	}
	raw, _ := json.Marshal(resp.Result)
	var h Hover
	if json.Unmarshal(raw, &h) == nil && h.Contents.Value != "" {
		return &h
	}
	return nil
}

// Close shuts down the gopls subprocess.
func (c *GoplsClient) Close() {
	if c == nil {
		return
	}
	_ = c.notify("exit", nil)
	_ = c.in.Close()
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
		_ = c.cmd.Wait()
	}
}

func (c *GoplsClient) call(method string, params any) (ResponseMessage, error) {
	id := c.nextID.Add(1)
	ch := make(chan ResponseMessage, 1)
	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()

	rawID, _ := json.Marshal(id)
	rawParams, _ := json.Marshal(params)
	err := writeMessage(c.in, RequestMessage{
		JSONRPC: "2.0",
		ID:      rawID,
		Method:  method,
		Params:  rawParams,
	})
	if err != nil {
		return ResponseMessage{}, err
	}
	resp, ok := <-ch
	if !ok {
		return ResponseMessage{}, fmt.Errorf("gopls closed")
	}
	return resp, nil
}

func (c *GoplsClient) notify(method string, params any) error {
	return writeMessage(c.in, NotificationMessage{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	})
}

func (c *GoplsClient) readLoop() {
	for {
		raw, err := readMessage(c.out)
		if err != nil {
			c.mu.Lock()
			for id, ch := range c.pending {
				close(ch)
				delete(c.pending, id)
			}
			c.mu.Unlock()
			return
		}
		var resp ResponseMessage
		if json.Unmarshal(raw, &resp) == nil && len(resp.ID) > 0 {
			var id int64
			if json.Unmarshal(resp.ID, &id) == nil {
				c.mu.Lock()
				ch, ok := c.pending[id]
				delete(c.pending, id)
				c.mu.Unlock()
				if ok {
					ch <- resp
				}
			}
		}
	}
}
