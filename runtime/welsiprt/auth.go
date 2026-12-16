package welsiprt

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
)

var (
	// ErrUnauthorized indicates missing or invalid authentication credentials (HTTP 401).
	ErrUnauthorized = NewDomainError("UNAUTHORIZED", "authentication required", http.StatusUnauthorized)
	// ErrForbidden indicates authenticated caller lacks required role/permission (HTTP 403).
	ErrForbidden = NewDomainError("FORBIDDEN", "insufficient permissions", http.StatusForbidden)
)

// Claims holds authenticated caller identity extracted by an Authenticator.
type Claims struct {
	Subject string            `json:"sub"`
	Roles   []string          `json:"roles,omitempty"`
	Raw     map[string]string `json:"raw,omitempty"`
	Data    any               `json:"-"`
}

// Authenticator validates an incoming HTTP request and extracts Claims.
type Authenticator interface {
	Authenticate(r *http.Request) (*Claims, error)
}

type claimsCtxKey struct{}

// WithClaims attaches Claims to ctx.
func WithClaims(ctx context.Context, c *Claims) context.Context {
	return context.WithValue(ctx, claimsCtxKey{}, c)
}

// ClaimsFromCtx retrieves Claims from ctx, if present.
func ClaimsFromCtx(ctx context.Context) (*Claims, bool) {
	if ctx == nil {
		return nil, false
	}
	if c, ok := ctx.Value(claimsCtxKey{}).(*Claims); ok && c != nil {
		return c, true
	}
	if rs, ok := RequestStateFromCtx(ctx); ok {
		if c := rs.Claims(); c != nil {
			return c, true
		}
	}
	return nil, false
}

// ClaimsData extracts a typed value stored in Claims.Data from ctx.
func ClaimsData[T any](ctx context.Context) (T, bool) {
	var zero T
	c, ok := ClaimsFromCtx(ctx)
	if !ok || c == nil || c.Data == nil {
		return zero, false
	}
	v, ok := c.Data.(T)
	return v, ok
}

// Authorizer evaluates whether authenticated claims satisfy a route auth rule (including resource-scoped rules).
type Authorizer interface {
	Authorize(ctx context.Context, claims *Claims, rule string, r *http.Request) error
}

// AuthorizerFunc adapts an ordinary function into an Authorizer.
type AuthorizerFunc func(ctx context.Context, claims *Claims, rule string, r *http.Request) error

func (fn AuthorizerFunc) Authorize(ctx context.Context, claims *Claims, rule string, r *http.Request) error {
	return fn(ctx, claims, rule, r)
}

// DefaultAuthorizer delegates role enforcement to RequireRole.
var DefaultAuthorizer Authorizer = AuthorizerFunc(func(_ context.Context, claims *Claims, rule string, _ *http.Request) error {
	return RequireRole(claims, rule)
})

// RequireRole checks that claims contains the required role (empty role allows any authenticated user).
func RequireRole(c *Claims, role string) error {
	if c == nil {
		return ErrUnauthorized
	}
	if role == "" || role == "user" || role == "any" || role == "*" {
		return nil
	}
	for _, r := range c.Roles {
		if r == role {
			return nil
		}
	}
	return ErrForbidden
}

// ClaimField extracts a claim value (e.g. "sub", "role", or custom Raw key) from ctx.
func ClaimField(ctx context.Context, key string) string {
	c, ok := ClaimsFromCtx(ctx)
	if !ok {
		return ""
	}
	if key == "sub" || key == "subject" {
		return c.Subject
	}
	if key == "role" {
		return FirstClaimRole(c)
	}
	return ClaimRawField(c, key)
}

// FirstClaimRole returns c.Roles[0] when present, avoiding context lookups when c is already in hand.
func FirstClaimRole(c *Claims) string {
	if c != nil && len(c.Roles) > 0 {
		return c.Roles[0]
	}
	return ""
}

// ClaimRawField returns c.Raw[key] when present, avoiding context lookups when c is already in hand.
func ClaimRawField(c *Claims, key string) string {
	if c != nil && c.Raw != nil {
		return c.Raw[key]
	}
	return ""
}

// BearerAuthenticator validates HS256 JWT Bearer tokens using pure Go stdlib.
type BearerAuthenticator struct {
	secret []byte
}

// NewBearerAuthenticator creates an HMAC-SHA256 JWT authenticator.
func NewBearerAuthenticator(secret string) *BearerAuthenticator {
	return &BearerAuthenticator{secret: []byte(secret)}
}

// SignToken signs claims into a compact HS256 JWT token string.
func SignToken(secret string, claims Claims) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	payloadBytes, _ := json.Marshal(claims)
	payload := base64.RawURLEncoding.EncodeToString(payloadBytes)
	signingInput := header + "." + payload
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signingInput))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return signingInput + "." + sig
}

func (a *BearerAuthenticator) Authenticate(r *http.Request) (*Claims, error) {
	hdr := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(hdr, "Bearer ") {
		return nil, ErrUnauthorized
	}
	tok := strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return nil, ErrUnauthorized
	}

	signingInput := parts[0] + "." + parts[1]
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte(signingInput))
	expectedSig := mac.Sum(nil)

	gotSig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !hmac.Equal(gotSig, expectedSig) {
		return nil, ErrUnauthorized
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, ErrUnauthorized
	}
	var claims Claims
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return nil, ErrUnauthorized
	}
	if claims.Subject == "" {
		return nil, ErrUnauthorized
	}
	return &claims, nil
}
