package dev

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"
)

// DevProxy is a zero-downtime reverse proxy that holds incoming requests during hot reload
// and releases them atomically onto the newly swapped backend target.
type DevProxy struct {
	mu          sync.Mutex
	target      *url.URL
	proxy       *httputil.ReverseProxy
	devtools    *DevTools
	reloading   bool
	readyCh     chan struct{}
	lastErr     error
	waitTimeout time.Duration
}

// NewDevProxy creates a DevProxy initially in the reloading state until SwapTarget is called.
func NewDevProxy() *DevProxy {
	return &DevProxy{
		reloading:   true,
		readyCh:     make(chan struct{}),
		waitTimeout: 5 * time.Second,
	}
}

// SetDevTools attaches the built-in DevTools dashboard handler.
func (p *DevProxy) SetDevTools(dt *DevTools) {
	p.mu.Lock()
	p.devtools = dt
	p.mu.Unlock()
}

// SetReloading pauses incoming requests until SwapTarget or AbortReload is called.
func (p *DevProxy) SetReloading() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.reloading {
		p.reloading = true
		p.readyCh = make(chan struct{})
		p.lastErr = nil
	}
}

// SwapTarget atomically switches the upstream backend and wakes all buffered requests.
func (p *DevProxy) SwapTarget(targetURL *url.URL) {
	rp := httputil.NewSingleHostReverseProxy(targetURL)
	p.mu.Lock()
	p.target = targetURL
	p.proxy = rp
	p.lastErr = nil
	if p.reloading {
		p.reloading = false
		close(p.readyCh)
	}
	p.mu.Unlock()
}

// AbortReload ends the reloading pause (keeping any previous healthy target or returning lastErr).
func (p *DevProxy) AbortReload(err error) {
	p.mu.Lock()
	p.lastErr = err
	if p.reloading {
		p.reloading = false
		close(p.readyCh)
	}
	p.mu.Unlock()
}

func (p *DevProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	dt := p.devtools
	p.mu.Unlock()
	if dt != nil && strings.HasPrefix(r.URL.Path, "/_welsip/devtools") {
		dt.ServeHTTP(w, r)
		return
	}

	for {
		p.mu.Lock()
		reloading := p.reloading
		ch := p.readyCh
		rp := p.proxy
		lastErr := p.lastErr
		p.mu.Unlock()

		if !reloading {
			if rp != nil {
				rp.ServeHTTP(w, r)
				return
			}
			msg := "welsip dev: backend not ready"
			if lastErr != nil {
				msg = "welsip dev compile error: " + lastErr.Error()
			}
			http.Error(w, msg, http.StatusServiceUnavailable)
			return
		}

		timer := time.NewTimer(p.waitTimeout)
		select {
		case <-ch:
			timer.Stop()
		case <-timer.C:
			http.Error(w, "welsip dev: reload timed out", http.StatusGatewayTimeout)
			return
		case <-r.Context().Done():
			timer.Stop()
			return
		}
	}
}
