package welsipapp

import (
	"net/http"

	"github.com/BawNer/welsip/benchmarks/welsipapp/internal/gen/adapters/httpstd"
	"github.com/BawNer/welsip/benchmarks/welsipapp/internal/gen/domain"
	"github.com/BawNer/welsip/benchmarks/welsipapp/internal/gen/ports"
	orderscreate "github.com/BawNer/welsip/benchmarks/welsipapp/internal/gen/usecase/orders_create"
	ordersget "github.com/BawNer/welsip/benchmarks/welsipapp/internal/gen/usecase/orders_get"
	ordersgetauth "github.com/BawNer/welsip/benchmarks/welsipapp/internal/gen/usecase/orders_get_auth"
	"github.com/BawNer/welsip/runtime/welsiprt"
)

type (
	CreateInput = ports.OrdersCreateInput
	OrderItem   = domain.OrderItem
)

type benchStaticAuth struct {
	claims *welsiprt.Claims
}

func (a benchStaticAuth) Authenticate(r *http.Request) (*welsiprt.Claims, error) {
	if r.Header.Get("Authorization") != "Bearer bench-token" {
		return nil, welsiprt.ErrUnauthorized
	}
	return a.claims, nil
}

// NewHandler returns the compiled welsip HTTP handler with internal routes disabled for parity.
func NewHandler() http.Handler {
	return httpstd.NewMuxWithDeps(
		welsiprt.HTTPMuxConfig{DisableInternalRoutes: true},
		httpstd.MuxDeps{
			Auth:          benchStaticAuth{claims: &welsiprt.Claims{Subject: "usr-42", Roles: []string{"user"}}},
			OrdersCreate:  orderscreate.New(),
			OrdersGet:     ordersget.New(),
			OrdersGetAuth: ordersgetauth.New(),
		},
	)
}

// ValidateCreate runs the compile-time generated input validator directly.
func ValidateCreate(in CreateInput) error {
	return in.Validate()
}
