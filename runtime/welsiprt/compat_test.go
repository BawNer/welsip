package welsiprt

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"net/netip"
	"testing"
	"time"
)

// Compile-time API compatibility contract for runtime/welsiprt public symbols.
func TestRuntimeAPICompatibilityContract(t *testing.T) {
	ctx := context.Background()

	var _ func(context.Context, func() (int, error)) *Future[int] = Async0[int]
	var _ func(context.Context, func(int) (int, error), int) *Future[int] = Async1[int, int]
	var _ func(context.Context) *Group = NewGroup
	var _ func(*Group, func() (int, error)) *Slot[int] = Group0[int]

	var _ func(int, int) int = Coalesce[int]
	var _ func([]int, func(int) string) []string = Map[int, string]
	var _ func([]int, func(int) bool) []int = Filter[int]
	var _ func([]int, string, func(string, int) string) string = Reduce[int, string]

	var _ func(string, string, int) *DomainError = NewDomainError
	var _ func(error) int = HTTPStatusOf
	var _ func(string, string) *ValidationError = NewValidationError
	var _ func(http.ResponseWriter, int, any) = WriteJSON
	var _ func(http.ResponseWriter, error) = WriteError
	var _ func(*http.Request, any) error = DecodeJSON

	var _ TxManager = NoopTxManager{}
	var _ func(context.Context, string, func(context.Context) error) error = Trace
	var _ func(context.Context, int, func(context.Context) error) error = Retry

	var _ CacheStore = NewMemoryCache()
	var _ func(context.Context, CacheStore, string, time.Duration, func(context.Context) (int, error)) (int, error) = Cached[int]

	var _ Authenticator = NewBearerAuthenticator("secret")
	var _ func(string, Claims) string = SignToken
	var _ func(*Claims, string) error = RequireRole
	var _ func(context.Context, string) string = ClaimField

	var _ func(int, time.Duration) *RateLimiter = NewRateLimiter
	var _ func(string) (int, time.Duration, error) = ParseRateLimit

	var _ EventBus = NewMemoryEventBus()
	var _ Worker = NewCronWorker("c", time.Second, func(context.Context) error { return nil })

	var _ *MetricsRegistry = DefaultMetrics
	var _ *HealthRegistry = DefaultHealth

	var _ func(string) ([]Migration, error) = LoadMigrationsFromDir
	_ = &Migrator{DB: (*sql.DB)(nil)}

	var _ func(http.Handler) http.Handler = RequestIDMiddleware
	var _ func(http.Handler) http.Handler = RecoveryMiddleware
	var _ func(ErrorWriter) func(http.Handler) http.Handler = RecoveryMiddlewareWithErrorWriter
	var _ func(http.Handler) http.Handler = AccessLogMiddleware
	var _ func(http.Handler, ...func(http.Handler) http.Handler) http.Handler = Chain
	var _ func(context.Context) string = RequestIDFromCtx

	// v1.1.0 API contracts
	var _ func(map[string]string) *ValidationError = NewValidationErrors
	var _ ErrorWriter = DefaultErrorWriter
	var _ Authorizer = DefaultAuthorizer
	var _ RateLimitStore = NewMemoryRateLimitStore()
	var _ func([]string) ([]netip.Prefix, error) = ParseTrustedProxies
	var _ func(*http.Request, []netip.Prefix) string = ClientIPWithTrustedProxies
	var _ func([]netip.Prefix) RateLimitKeyFunc = RateLimitKeyByIP
	var _ func([]netip.Prefix) RateLimitKeyFunc = RateLimitKeyByUserOrIP
	var _ func(CSRFConfig) func(http.Handler) http.Handler = CSRFMiddleware
	var _ func(context.Context, int) = SetStatus
	var _ func(context.Context, string, string) = SetHeader
	var _ func(context.Context, Cookie) = SetCookie
	var _ func(context.Context, string, string) = ClearCookie
	var _ func(context.Context, string, string, io.Reader) = SetStream
	var _ func(*http.Request, string) (*UploadedFile, error) = ParseMultipartFile
	var _ func(string) (int64, error) = ParseSizeBytes
	_ = HTTPMuxConfig{}

	// v1.2.0 API contracts
	var _ func(*http.Request, any) error = DecodeJSONOptional
	var _ func(*http.Request, int64) error = ParseMultipartForm
	var _ func(string, http.Handler) http.Handler = StripPrefixPreservePattern
	_ = ErrInvalidJSON
	_ = ErrBodyTooLarge
	_ = ErrInvalidMultipart
	_ = Null[string]()
	_ = Some("ok")

	// v1.4.0 API contracts
	var _ int64 = DefaultMaxBodyBytes
	var _ func(http.ResponseWriter, *http.Request, any, int64) error = DecodeJSONWithLimit
	var _ func(http.ResponseWriter, *http.Request, any, int64) error = DecodeJSONOptionalWithLimit
	var _ func(http.ResponseWriter, *http.Request, int64, int64) error = ParseMultipartFormWithLimit
	var _ func([]ValidationIssue) *ValidationError = NewValidationIssues
	var _ func(string) bool = IsValidEmail
	_ = ValidationIssue{}

	// v1.5.0 API contracts
	var _ func() *RequestState = NewRequestState
	var _ func(context.Context, *RequestState) context.Context = WithRequestState
	var _ func(context.Context) (*RequestState, bool) = RequestStateFromCtx
	_ = ctx
}
