package lsp

import (
	"bufio"
	"encoding/json"
	"io"
	"sync"
)

// Server implements a zero-dependency Language Server Protocol server for .gwan files.
type Server struct {
	in       *bufio.Reader
	out      io.Writer
	outMu    sync.Mutex
	docs     map[string]string
	docsMu   sync.RWMutex
	shutdown bool
}

// NewServer constructs an LSP Server reading from in and writing to out.
func NewServer(in io.Reader, out io.Writer) *Server {
	return &Server{
		in:   bufio.NewReader(in),
		out:  out,
		docs: make(map[string]string),
	}
}

// Serve runs the JSON-RPC loop until EOF or exit.
func (s *Server) Serve() error {
	for {
		raw, err := readMessage(s.in)
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}

		var req RequestMessage
		if err := json.Unmarshal(raw, &req); err != nil {
			continue
		}
		if exitNow := s.handle(req); exitNow {
			return nil
		}
	}
}

func (s *Server) handle(req RequestMessage) bool {
	switch req.Method {
	case "initialize":
		s.reply(req.ID, map[string]any{
			"capabilities": map[string]any{
				"textDocumentSync": 1, // Full sync
				"completionProvider": map[string]any{
					"triggerCharacters": []string{"<", "@", "."},
				},
				"hoverProvider": true,
			},
			"serverInfo": map[string]any{
				"name":    "gwan-ls",
				"version": "0.4.0",
			},
		})
	case "initialized":
		// no-op
	case "shutdown":
		s.shutdown = true
		s.reply(req.ID, nil)
	case "exit":
		return true
	case "textDocument/didOpen":
		var p struct {
			TextDocument struct {
				URI  string `json:"uri"`
				Text string `json:"text"`
			} `json:"textDocument"`
		}
		if json.Unmarshal(req.Params, &p) == nil {
			s.setAndPublish(p.TextDocument.URI, p.TextDocument.Text)
		}
	case "textDocument/didChange":
		var p struct {
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
			ContentChanges []struct {
				Text string `json:"text"`
			} `json:"contentChanges"`
		}
		if json.Unmarshal(req.Params, &p) == nil && len(p.ContentChanges) > 0 {
			s.setAndPublish(p.TextDocument.URI, p.ContentChanges[len(p.ContentChanges)-1].Text)
		}
	case "textDocument/didSave":
		var p struct {
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
			Text *string `json:"text"`
		}
		if json.Unmarshal(req.Params, &p) == nil {
			if p.Text != nil {
				s.setAndPublish(p.TextDocument.URI, *p.Text)
			} else {
				s.docsMu.RLock()
				text := s.docs[p.TextDocument.URI]
				s.docsMu.RUnlock()
				s.publishDiagnostics(p.TextDocument.URI, text)
			}
		}
	case "textDocument/completion":
		var p struct {
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
			Position Position `json:"position"`
		}
		if json.Unmarshal(req.Params, &p) == nil {
			s.docsMu.RLock()
			text := s.docs[p.TextDocument.URI]
			s.docsMu.RUnlock()
			items := Complete(text, p.Position.Line, p.Position.Character)
			s.reply(req.ID, map[string]any{
				"isIncomplete": false,
				"items":        items,
			})
		}
	case "textDocument/hover":
		var p struct {
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
			Position Position `json:"position"`
		}
		if json.Unmarshal(req.Params, &p) == nil {
			s.docsMu.RLock()
			text := s.docs[p.TextDocument.URI]
			s.docsMu.RUnlock()
			s.reply(req.ID, HoverAt(text, p.Position.Line, p.Position.Character))
		}
	default:
		if len(req.ID) > 0 {
			s.reply(req.ID, nil)
		}
	}
	return false
}

func (s *Server) setAndPublish(uri, text string) {
	s.docsMu.Lock()
	s.docs[uri] = text
	s.docsMu.Unlock()
	s.publishDiagnostics(uri, text)
}

func (s *Server) publishDiagnostics(uri, text string) {
	diags := AnalyzeDocument(uri, text)
	if diags == nil {
		diags = []Diagnostic{}
	}
	s.notify("textDocument/publishDiagnostics", map[string]any{
		"uri":         uri,
		"diagnostics": diags,
	})
}

func (s *Server) reply(id json.RawMessage, result any) {
	if len(id) == 0 {
		return
	}
	s.outMu.Lock()
	defer s.outMu.Unlock()
	_ = writeMessage(s.out, ResponseMessage{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	})
}

func (s *Server) notify(method string, params any) {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	_ = writeMessage(s.out, NotificationMessage{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	})
}
