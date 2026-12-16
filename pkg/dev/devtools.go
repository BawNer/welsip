package dev

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/BawNer/welsip/pkg/compiler"
	"github.com/BawNer/welsip/pkg/ir"
)

//go:embed devtools_ui.html
var devtoolsHTML []byte

// DevToolsEvent records a build/reload lifecycle event shown in the DevTools UI.
type DevToolsEvent struct {
	Time    string `json:"time"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

type dtField struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	JSONName string `json:"jsonName"`
	From     string `json:"from,omitempty"`
}

type dtEntity struct {
	Name   string    `json:"name"`
	File   string    `json:"file"`
	Fields []dtField `json:"fields"`
}

type dtError struct {
	Name       string `json:"name"`
	Message    string `json:"message"`
	HTTPStatus int    `json:"httpStatus"`
}

type dtStore struct {
	Port   string `json:"port"`
	Entity string `json:"entity"`
	Key    string `json:"key"`
	Kind   string `json:"kind"`
}

type dtRoute struct {
	Method    string `json:"method"`
	Path      string `json:"path"`
	Status    int    `json:"status"`
	Auth      string `json:"auth,omitempty"`
	RateLimit string `json:"rateLimit,omitempty"`
}

type dtDecorator struct {
	Name string `json:"name"`
	Arg  string `json:"arg,omitempty"`
}

type dtInject struct {
	VarName string `json:"varName"`
	Type    string `json:"type"`
}

type dtFeature struct {
	Name        string        `json:"name"`
	File        string        `json:"file"`
	Route       *dtRoute      `json:"route,omitempty"`
	RPC         string        `json:"rpc,omitempty"`
	Cron        string        `json:"cron,omitempty"`
	Subscribe   string        `json:"subscribe,omitempty"`
	InputFields []dtField     `json:"inputFields,omitempty"`
	Decorators  []dtDecorator `json:"decorators,omitempty"`
	Injects     []dtInject    `json:"injects,omitempty"`
}

// DevToolsState is the JSON snapshot served to the DevTools UI and SSE stream.
type DevToolsState struct {
	Status      string          `json:"status"`
	Module      string          `json:"module"`
	LastError   string          `json:"lastError,omitempty"`
	LastBuildMs int64           `json:"lastBuildMs"`
	LastReason  string          `json:"lastReason,omitempty"`
	Entities    []dtEntity      `json:"entities,omitempty"`
	Errors      []dtError       `json:"errors,omitempty"`
	Stores      []dtStore       `json:"stores,omitempty"`
	Components  []dtFeature     `json:"components,omitempty"`
	Features    []dtFeature     `json:"features,omitempty"`
	Events      []DevToolsEvent `json:"events,omitempty"`
}

// DevTools provides a built-in Nuxt-style developer dashboard at /_welsip/devtools.
type DevTools struct {
	mu      sync.RWMutex
	state   DevToolsState
	clients map[chan []byte]struct{}
}

// NewDevTools constructs a DevTools state store and HTTP handler.
func NewDevTools() *DevTools {
	return &DevTools{
		state: DevToolsState{
			Status: "reloading",
		},
		clients: make(map[chan []byte]struct{}),
	}
}

// SetReloading marks a build in progress and notifies connected SSE clients.
func (d *DevTools) SetReloading(reason string) {
	d.mu.Lock()
	d.state.Status = "reloading"
	d.state.LastReason = reason
	d.appendEventLocked("reloading", "Rebuilding ("+reason+")")
	payload := d.marshalStateLocked()
	d.mu.Unlock()
	d.broadcast(payload)
}

// SetReady updates DevTools with the compiled Clean Architecture IR and clears errors.
func (d *DevTools) SetReady(proj *ir.Project, elapsedMs int64, stats compiler.WriteStats, reason string) {
	d.mu.Lock()
	d.state.Status = "ready"
	d.state.LastError = ""
	d.state.LastBuildMs = elapsedMs
	d.state.LastReason = reason
	if proj != nil {
		d.state.Module = proj.ModulePath
		d.populateProjectLocked(proj)
	}
	msg := fmt.Sprintf("Ready in %dms (%d written, %d unchanged) — %s", elapsedMs, stats.Written, stats.Unchanged, reason)
	d.appendEventLocked("ready", msg)
	payload := d.marshalStateLocked()
	d.mu.Unlock()
	d.broadcast(payload)
}

// SetError records a compile/build error and notifies connected SSE clients.
func (d *DevTools) SetError(err error, elapsedMs int64, reason string) {
	d.mu.Lock()
	d.state.Status = "error"
	d.state.LastBuildMs = elapsedMs
	d.state.LastReason = reason
	if err != nil {
		d.state.LastError = err.Error()
		d.appendEventLocked("error", err.Error())
	}
	payload := d.marshalStateLocked()
	d.mu.Unlock()
	d.broadcast(payload)
}

func (d *DevTools) populateProjectLocked(proj *ir.Project) {
	d.state.Entities = nil
	d.state.Errors = nil
	d.state.Stores = nil
	d.state.Components = nil
	d.state.Features = nil

	for _, df := range proj.Domain {
		for _, ent := range df.Entities {
			de := dtEntity{Name: ent.Name, File: df.RelPath}
			for _, f := range ent.Fields {
				de.Fields = append(de.Fields, dtField{Name: f.Name, Type: f.Type, JSONName: f.JSONName})
			}
			d.state.Entities = append(d.state.Entities, de)
		}
		for _, er := range df.Errors {
			d.state.Errors = append(d.state.Errors, dtError{
				Name:       er.Name,
				Message:    er.Message,
				HTTPStatus: er.HTTPStatus,
			})
		}
	}

	seenStore := map[string]bool{}
	collectStores := func(unit ir.Feature) {
		for _, st := range unit.Stores {
			if seenStore[st.Port] {
				continue
			}
			seenStore[st.Port] = true
			d.state.Stores = append(d.state.Stores, dtStore{
				Port:   st.Port,
				Entity: st.Entity,
				Key:    st.Key,
				Kind:   "memstore",
			})
		}
		for _, blk := range unit.ExtraBlocks {
			if blk.Type == "sql" {
				portName := blk.Attrs["port"]
				if portName != "" && !seenStore[portName] {
					seenStore[portName] = true
					d.state.Stores = append(d.state.Stores, dtStore{
						Port:   portName,
						Entity: "SQL",
						Key:    "-",
						Kind:   "sqlstore",
					})
				}
			}
		}
	}
	toDTFeature := func(unit ir.Feature) dtFeature {
		df := dtFeature{Name: unit.Name, File: unit.RelPath}
		if unit.Route != nil {
			df.Route = &dtRoute{
				Method:    unit.Route.Method,
				Path:      unit.Route.Path,
				Status:    unit.Route.Status,
				Auth:      unit.Route.Auth,
				RateLimit: unit.Route.RateLimit,
			}
		}
		if unit.RPC != nil {
			df.RPC = unit.RPC.Service + "." + unit.RPC.Method
		}
		if unit.Cron != nil {
			df.Cron = unit.Cron.Every
		}
		if unit.Subscribe != nil {
			df.Subscribe = unit.Subscribe.Topic
		}
		if unit.Contract != nil {
			for _, f := range unit.Contract.Input {
				df.InputFields = append(df.InputFields, dtField{
					Name:     f.Name,
					Type:     f.Type,
					JSONName: f.JSONName,
					From:     f.From,
				})
			}
		}
		for _, dec := range unit.Decorators {
			df.Decorators = append(df.Decorators, dtDecorator{Name: dec.Name, Arg: dec.Arg})
		}
		for _, inj := range unit.Injects {
			df.Injects = append(df.Injects, dtInject{VarName: inj.VarName, Type: inj.Type})
		}
		return df
	}

	for _, comp := range proj.Components {
		collectStores(comp)
		d.state.Components = append(d.state.Components, toDTFeature(comp))
	}
	for _, feat := range proj.Features {
		collectStores(feat)
		d.state.Features = append(d.state.Features, toDTFeature(feat))
	}
}

func (d *DevTools) appendEventLocked(status, msg string) {
	d.state.Events = append(d.state.Events, DevToolsEvent{
		Time:    time.Now().Format("15:04:05"),
		Status:  status,
		Message: msg,
	})
	if len(d.state.Events) > 50 {
		d.state.Events = d.state.Events[len(d.state.Events)-50:]
	}
}

func (d *DevTools) marshalStateLocked() []byte {
	b, _ := json.Marshal(d.state)
	return b
}

func (d *DevTools) snapshotJSON() []byte {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.marshalStateLocked()
}

func (d *DevTools) broadcast(payload []byte) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	for ch := range d.clients {
		select {
		case ch <- payload:
		default:
		}
	}
}

func (d *DevTools) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimSuffix(r.URL.Path, "/")
	switch p {
	case "/_welsip/devtools":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(devtoolsHTML)
	case "/_welsip/devtools/api/state":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(d.snapshotJSON())
	case "/_welsip/devtools/api/events":
		d.serveSSE(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (d *DevTools) serveSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := make(chan []byte, 8)
	d.mu.Lock()
	d.clients[ch] = struct{}{}
	initial := d.marshalStateLocked()
	d.mu.Unlock()

	defer func() {
		d.mu.Lock()
		delete(d.clients, ch)
		d.mu.Unlock()
	}()

	_, _ = fmt.Fprintf(w, "data: %s\n\n", initial)
	flusher.Flush()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-ch:
			_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
			flusher.Flush()
		}
	}
}
