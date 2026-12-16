package dev

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/BawNer/welsip/pkg/compiler"
	"github.com/BawNer/welsip/pkg/ir"
)

func TestDevProxyBuffersDuringHotSwap(t *testing.T) {
	v1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("v1"))
	}))
	defer v1.Close()

	v2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("v2"))
	}))
	defer v2.Close()

	proxy := NewDevProxy()
	u1, _ := url.Parse(v1.URL)
	proxy.SwapTarget(u1)

	front := httptest.NewServer(proxy)
	defer front.Close()

	// Verify v1 works
	resp1, err := http.Get(front.URL + "/ping")
	if err != nil {
		t.Fatal(err)
	}
	b1, _ := io.ReadAll(resp1.Body)
	_ = resp1.Body.Close()
	if string(b1) != "v1" {
		t.Fatalf("expected v1, got %q", string(b1))
	}

	// Enter reloading state (simulating compilation)
	proxy.SetReloading()

	type result struct {
		status int
		body   string
		err    error
	}
	resCh := make(chan result, 1)
	go func() {
		r, reqErr := http.Get(front.URL + "/ping")
		if reqErr != nil {
			resCh <- result{err: reqErr}
			return
		}
		defer r.Body.Close()
		body, _ := io.ReadAll(r.Body)
		resCh <- result{status: r.StatusCode, body: string(body)}
	}()

	// Give the concurrent request time to block on DevProxy
	time.Sleep(60 * time.Millisecond)

	// Swap to v2 — buffered request must seamlessly hit v2!
	u2, _ := url.Parse(v2.URL)
	proxy.SwapTarget(u2)

	got := <-resCh
	if got.err != nil {
		t.Fatalf("buffered request failed: %v", got.err)
	}
	if got.status != http.StatusOK || got.body != "v2" {
		t.Fatalf("expected 200 v2, got %d %q", got.status, got.body)
	}
}

func TestDevToolsDuringReloadAndError(t *testing.T) {
	dt := NewDevTools()
	proxy := NewDevProxy()
	proxy.SetDevTools(dt)
	// Proxy stays in reloading state; DevTools must still respond immediately.
	front := httptest.NewServer(proxy)
	defer front.Close()

	resp, err := http.Get(front.URL + "/_welsip/devtools")
	if err != nil {
		t.Fatal(err)
	}
	htmlBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(htmlBytes), "welsip DevTools") {
		t.Fatalf("unexpected DevTools HTML response: %d", resp.StatusCode)
	}

	proj := &ir.Project{
		ModulePath: "orders",
		Domain: []ir.DomainFile{{
			RelPath:  "domain/order.wsp",
			Entities: []ir.Entity{{Name: "Order"}},
		}},
		Features: []ir.Feature{{
			Name:    "OrdersCreate",
			RelPath: "features/orders/create.wsp",
			Route:   &ir.Route{Method: "POST", Path: "/api/v1/orders", Status: 201},
		}},
	}
	dt.SetReady(proj, 42, compiler.WriteStats{Written: 3}, "initial")

	stateResp, err := http.Get(front.URL + "/_welsip/devtools/api/state")
	if err != nil {
		t.Fatal(err)
	}
	var st DevToolsState
	if err := json.NewDecoder(stateResp.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	_ = stateResp.Body.Close()
	if st.Status != "ready" || st.Module != "orders" || len(st.Entities) != 1 || len(st.Features) != 1 {
		t.Fatalf("unexpected DevToolsState: %+v", st)
	}

	dt.SetError(errors.New("create.wsp:12: syntax error"), 10, "save")
	errResp, err := http.Get(front.URL + "/_welsip/devtools/api/state")
	if err != nil {
		t.Fatal(err)
	}
	var stErr DevToolsState
	if err := json.NewDecoder(errResp.Body).Decode(&stErr); err != nil {
		t.Fatal(err)
	}
	_ = errResp.Body.Close()
	if stErr.Status != "error" || !strings.Contains(stErr.LastError, "create.wsp:12") {
		t.Fatalf("expected error state in DevTools, got %+v", stErr)
	}
}
