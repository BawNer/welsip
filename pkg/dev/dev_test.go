package dev

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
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
