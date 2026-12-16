package welsiprt

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// SameSite controls cookie SameSite policy without requiring net/http inside usecases.
type SameSite int

const (
	SameSiteDefault SameSite = iota
	SameSiteLax
	SameSiteStrict
	SameSiteNone
)

// Cookie describes an HTTP response cookie configurable from clean-architecture usecases.
type Cookie struct {
	Name     string
	Value    string
	Path     string
	Domain   string
	MaxAge   int
	Expires  time.Time
	Secure   bool
	HttpOnly bool
	SameSite SameSite
}

// StreamBody represents a non-JSON streaming/binary response body configured via SetStream.
type StreamBody struct {
	ContentType   string
	Filename      string
	ContentLength int64
	Body          io.Reader
}

// UploadedFile represents a multipart uploaded file extracted by httpstd without leaking net/http types.
type UploadedFile struct {
	Filename    string
	Size        int64
	ContentType string
	openFn      func() (io.ReadCloser, error)
}

// NewUploadedFile creates an UploadedFile backed by openFn (for use by adapters and unit tests).
func NewUploadedFile(filename string, size int64, contentType string, openFn func() (io.ReadCloser, error)) *UploadedFile {
	return &UploadedFile{
		Filename:    filename,
		Size:        size,
		ContentType: contentType,
		openFn:      openFn,
	}
}

// Open opens the uploaded file stream for reading. Callers should close the returned ReadCloser.
func (f *UploadedFile) Open() (io.ReadCloser, error) {
	if f == nil || f.openFn == nil {
		return nil, errors.New("uploaded file is empty")
	}
	return f.openFn()
}

// ReadAll reads the entire uploaded file into memory.
func (f *UploadedFile) ReadAll() ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// ResponseMeta stores dynamic HTTP response overrides (status, headers, cookies, stream)
// populated by usecases via ctx without importing net/http.
type ResponseMeta struct {
	mu      sync.Mutex
	Status  int
	Headers http.Header
	Cookies []Cookie
	Stream  *StreamBody
	applied bool
}

type responseMetaCtxKey struct{}
type requestStateCtxKey struct{}

// RequestState bundles per-request metadata (ResponseMeta, request info, after-hooks, and authenticated Claims)
// into a single context value so generated HTTP handlers perform only one context.WithValue allocation per request.
type RequestState struct {
	Meta           *ResponseMeta
	meta           ResponseMeta
	req            *http.Request
	trustedProxies []netip.Prefix
	bgPool         *BackgroundPool
	claims         atomic.Pointer[Claims]
	afterHooks     []func(context.Context) error
	hasAfter       atomic.Bool
}

// NewRequestState creates a RequestState initialized with a fresh embedded ResponseMeta.
func NewRequestState() *RequestState {
	rs := &RequestState{}
	rs.Meta = &rs.meta
	return rs
}

// NewRequestStateForRequest creates a RequestState bound to r and trustedProxies.
func NewRequestStateForRequest(r *http.Request, trustedProxies []netip.Prefix) *RequestState {
	rs := &RequestState{req: r, trustedProxies: trustedProxies}
	rs.Meta = &rs.meta
	return rs
}

// NewRequestStateForConfig creates a RequestState bound to r, trustedProxies, and bgPool.
func NewRequestStateForConfig(r *http.Request, trustedProxies []netip.Prefix, bgPool *BackgroundPool) *RequestState {
	rs := &RequestState{req: r, trustedProxies: trustedProxies, bgPool: bgPool}
	rs.Meta = &rs.meta
	return rs
}

// BackgroundPoolFromCtx returns the request's configured BackgroundPool or DefaultBackgroundPool().
func BackgroundPoolFromCtx(ctx context.Context) *BackgroundPool {
	if rs, ok := RequestStateFromCtx(ctx); ok && rs.bgPool != nil {
		return rs.bgPool
	}
	return DefaultBackgroundPool()
}

// After schedules fn to run asynchronously after the HTTP response is written on success.
// If RequestState is absent from ctx (e.g. unit tests without HTTP), fn is submitted immediately to DefaultBackgroundPool.
func After(ctx context.Context, fn func(context.Context) error) {
	if fn == nil {
		return
	}
	if rs, ok := RequestStateFromCtx(ctx); ok {
		rs.meta.mu.Lock()
		rs.afterHooks = append(rs.afterHooks, fn)
		rs.hasAfter.Store(true)
		rs.meta.mu.Unlock()
		return
	}
	DefaultBackgroundPool().Submit(ctx, "after", fn)
}

// RunAfterHooks dispatches any deferred After callbacks to the configured BackgroundPool.
// It performs a single atomic load and returns immediately when no callbacks were registered.
func (rs *RequestState) RunAfterHooks(ctx context.Context, name string) {
	if rs == nil || !rs.hasAfter.Load() {
		return
	}
	rs.meta.mu.Lock()
	hooks := rs.afterHooks
	rs.afterHooks = nil
	rs.meta.mu.Unlock()
	if len(hooks) == 0 {
		return
	}
	pool := rs.bgPool
	if pool == nil {
		pool = DefaultBackgroundPool()
	}
	for _, fn := range hooks {
		pool.Submit(ctx, "after:"+name, fn)
	}
}

// WithRequestState attaches rs to ctx.
func WithRequestState(ctx context.Context, rs *RequestState) context.Context {
	return context.WithValue(ctx, requestStateCtxKey{}, rs)
}

// RequestStateFromCtx retrieves RequestState from ctx, if present.
func RequestStateFromCtx(ctx context.Context) (*RequestState, bool) {
	if ctx == nil {
		return nil, false
	}
	rs, ok := ctx.Value(requestStateCtxKey{}).(*RequestState)
	return rs, ok && rs != nil
}

// RequestClientIP returns the client IP address for the current request, respecting configured TrustedProxies.
func RequestClientIP(ctx context.Context) string {
	rs, ok := RequestStateFromCtx(ctx)
	if !ok || rs.req == nil {
		return ""
	}
	return ClientIPWithTrustedProxies(rs.req, rs.trustedProxies)
}

// RequestUserAgent returns the User-Agent header of the current request, or "" if unavailable.
func RequestUserAgent(ctx context.Context) string {
	rs, ok := RequestStateFromCtx(ctx)
	if !ok || rs.req == nil {
		return ""
	}
	return rs.req.UserAgent()
}

// RequestHost returns the request host, honoring X-Forwarded-Host when RemoteAddr matches TrustedProxies.
func RequestHost(ctx context.Context) string {
	rs, ok := RequestStateFromCtx(ctx)
	if !ok || rs.req == nil {
		return ""
	}
	if len(rs.trustedProxies) > 0 && isTrustedAddr(remoteHostIP(rs.req.RemoteAddr), rs.trustedProxies) {
		if xfh := strings.TrimSpace(rs.req.Header.Get("X-Forwarded-Host")); xfh != "" {
			if idx := strings.IndexByte(xfh, ','); idx >= 0 {
				xfh = strings.TrimSpace(xfh[:idx])
			}
			if xfh != "" {
				return xfh
			}
		}
	}
	return rs.req.Host
}

// RequestScheme returns the request scheme ("http" or "https"), honoring X-Forwarded-Proto when TrustedProxies matches.
func RequestScheme(ctx context.Context) string {
	rs, ok := RequestStateFromCtx(ctx)
	if !ok || rs.req == nil {
		return ""
	}
	if len(rs.trustedProxies) > 0 && isTrustedAddr(remoteHostIP(rs.req.RemoteAddr), rs.trustedProxies) {
		if xfp := strings.TrimSpace(rs.req.Header.Get("X-Forwarded-Proto")); xfp != "" {
			if idx := strings.IndexByte(xfp, ','); idx >= 0 {
				xfp = strings.TrimSpace(xfp[:idx])
			}
			xfp = strings.ToLower(xfp)
			if xfp == "http" || xfp == "https" {
				return xfp
			}
		}
	}
	if rs.req.TLS != nil {
		return "https"
	}
	if rs.req.URL != nil && rs.req.URL.Scheme != "" {
		return strings.ToLower(rs.req.URL.Scheme)
	}
	return "http"
}

// RequestHeader returns the value of request header key from ctx, or "" if unavailable.
func RequestHeader(ctx context.Context, key string) string {
	rs, ok := RequestStateFromCtx(ctx)
	if !ok || rs.req == nil {
		return ""
	}
	return rs.req.Header.Get(key)
}

// SetClaims stores authenticated caller Claims atomically (lock-free).
func (rs *RequestState) SetClaims(c *Claims) {
	if rs == nil {
		return
	}
	rs.claims.Store(c)
}

// Claims retrieves the authenticated caller Claims stored on rs atomically (lock-free).
func (rs *RequestState) Claims() *Claims {
	if rs == nil {
		return nil
	}
	return rs.claims.Load()
}

// NewResponseMeta constructs an empty ResponseMeta.
func NewResponseMeta() *ResponseMeta {
	return &ResponseMeta{}
}

// WithResponseMeta attaches m to ctx.
func WithResponseMeta(ctx context.Context, m *ResponseMeta) context.Context {
	return context.WithValue(ctx, responseMetaCtxKey{}, m)
}

// ResponseMetaFromCtx retrieves ResponseMeta from ctx, if present.
func ResponseMetaFromCtx(ctx context.Context) (*ResponseMeta, bool) {
	if ctx == nil {
		return nil, false
	}
	if m, ok := ctx.Value(responseMetaCtxKey{}).(*ResponseMeta); ok && m != nil {
		return m, true
	}
	if rs, ok := RequestStateFromCtx(ctx); ok && rs.Meta != nil {
		return rs.Meta, true
	}
	return nil, false
}

// SetStatus overrides the route's default HTTP status code for the current response (e.g. 200 vs 201).
func SetStatus(ctx context.Context, status int) {
	if status < 100 || status > 599 {
		return
	}
	if m, ok := ResponseMetaFromCtx(ctx); ok {
		m.mu.Lock()
		m.Status = status
		m.mu.Unlock()
	}
}

// SetHeader sets a response HTTP header from within a usecase.
func SetHeader(ctx context.Context, key, value string) {
	if m, ok := ResponseMetaFromCtx(ctx); ok {
		m.mu.Lock()
		if m.Headers == nil {
			m.Headers = make(http.Header)
		}
		m.Headers.Set(key, value)
		m.mu.Unlock()
	}
}

// AddHeader appends a response HTTP header value from within a usecase.
func AddHeader(ctx context.Context, key, value string) {
	if m, ok := ResponseMetaFromCtx(ctx); ok {
		m.mu.Lock()
		if m.Headers == nil {
			m.Headers = make(http.Header)
		}
		m.Headers.Add(key, value)
		m.mu.Unlock()
	}
}

// SetCookie schedules an HTTP Set-Cookie header on the current response.
func SetCookie(ctx context.Context, c Cookie) {
	if c.Name == "" {
		return
	}
	if c.Path == "" {
		c.Path = "/"
	}
	if m, ok := ResponseMetaFromCtx(ctx); ok {
		m.mu.Lock()
		m.Cookies = append(m.Cookies, c)
		m.mu.Unlock()
	}
}

// ClearCookie schedules cookie deletion (Max-Age=-1) on the current response.
func ClearCookie(ctx context.Context, name, path string) {
	if path == "" {
		path = "/"
	}
	SetCookie(ctx, Cookie{
		Name:     name,
		Value:    "",
		Path:     path,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0).UTC(),
		HttpOnly: true,
	})
}

// SetStream marks the current response as a binary/streaming payload instead of JSON.
func SetStream(ctx context.Context, contentType, filename string, body io.Reader) {
	if m, ok := ResponseMetaFromCtx(ctx); ok {
		m.mu.Lock()
		m.Stream = &StreamBody{
			ContentType:   contentType,
			Filename:      filename,
			ContentLength: -1,
			Body:          body,
		}
		m.mu.Unlock()
	}
}

// ApplyHeadersAndCookies writes queued headers and cookies onto w once before WriteHeader.
func (m *ResponseMeta) ApplyHeadersAndCookies(w http.ResponseWriter) {
	if m == nil || w == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.applied {
		return
	}
	for k, vals := range m.Headers {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	for _, c := range m.Cookies {
		http.SetCookie(w, toHTTPCookie(c))
	}
	m.applied = true
}

// WriteResponse applies response metadata and writes either the stream payload or JSON body.
func (m *ResponseMeta) WriteResponse(w http.ResponseWriter, defaultStatus int, body any) {
	status := defaultStatus
	var stream *StreamBody
	if m != nil {
		m.ApplyHeadersAndCookies(w)
		m.mu.Lock()
		if m.Status > 0 {
			status = m.Status
		}
		stream = m.Stream
		m.mu.Unlock()
	}
	if status <= 0 {
		status = http.StatusOK
	}

	if stream != nil {
		if w.Header().Get("Content-Type") == "" {
			ct := stream.ContentType
			if ct == "" {
				ct = "application/octet-stream"
			}
			w.Header().Set("Content-Type", ct)
		}
		if stream.Filename != "" && w.Header().Get("Content-Disposition") == "" {
			base := filepath.Base(stream.Filename)
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": base}))
		}
		if stream.ContentLength >= 0 && w.Header().Get("Content-Length") == "" {
			w.Header().Set("Content-Length", strconv.FormatInt(stream.ContentLength, 10))
		}
		w.WriteHeader(status)
		if stream.Body != nil && status != http.StatusNoContent {
			_, _ = io.Copy(w, stream.Body)
			if cl, ok := stream.Body.(io.Closer); ok {
				_ = cl.Close()
			}
		}
		return
	}

	WriteJSON(w, status, body)
}

func toHTTPCookie(c Cookie) *http.Cookie {
	ss := http.SameSiteDefaultMode
	switch c.SameSite {
	case SameSiteLax:
		ss = http.SameSiteLaxMode
	case SameSiteStrict:
		ss = http.SameSiteStrictMode
	case SameSiteNone:
		ss = http.SameSiteNoneMode
	}
	return &http.Cookie{
		Name:     c.Name,
		Value:    c.Value,
		Path:     c.Path,
		Domain:   c.Domain,
		MaxAge:   c.MaxAge,
		Expires:  c.Expires,
		Secure:   c.Secure,
		HttpOnly: c.HttpOnly,
		SameSite: ss,
	}
}

// ParseMultipartFile extracts an UploadedFile from a multipart/form-data request.
// Returns (nil, nil) if the field was not supplied.
func ParseMultipartFile(r *http.Request, field string) (*UploadedFile, error) {
	f, fh, err := r.FormFile(field)
	if err != nil {
		if errors.Is(err, http.ErrMissingFile) {
			return nil, nil
		}
		return nil, NewValidationError(field, "invalid uploaded file: "+err.Error())
	}
	_ = f.Close()
	return NewUploadedFile(
		fh.Filename,
		fh.Size,
		fh.Header.Get("Content-Type"),
		func() (io.ReadCloser, error) {
			return fh.Open()
		},
	), nil
}

// ParseSizeBytes parses human-readable byte sizes like "32MB", "10MiB", "512KB", or "1048576".
func ParseSizeBytes(spec string) (int64, error) {
	s := strings.TrimSpace(spec)
	if s == "" {
		return 0, fmt.Errorf("empty byte size")
	}
	upper := strings.ToUpper(s)
	suffixes := []struct {
		suffix string
		mult   int64
	}{
		{"GIB", 1024 * 1024 * 1024},
		{"GB", 1000 * 1000 * 1000},
		{"MIB", 1024 * 1024},
		{"MB", 1000 * 1000},
		{"KIB", 1024},
		{"KB", 1000},
		{"B", 1},
	}
	for _, entry := range suffixes {
		if strings.HasSuffix(upper, entry.suffix) {
			numStr := strings.TrimSpace(s[:len(s)-len(entry.suffix)])
			n, err := strconv.ParseInt(numStr, 10, 64)
			if err != nil || n <= 0 {
				return 0, fmt.Errorf("invalid byte size %q", spec)
			}
			return n * entry.mult, nil
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid byte size %q", spec)
	}
	return n, nil
}
