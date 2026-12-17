package welsipv10app

import (
	"net/http"

	"github.com/BawNer/gwan/runtime/gwanrt"
	"github.com/BawNer/welsip/benchmarks/welsipv10app/internal/gen/adapters/httpstd"
	"github.com/BawNer/welsip/benchmarks/welsipv10app/internal/gen/domain"
	"github.com/BawNer/welsip/benchmarks/welsipv10app/internal/gen/ports"
	orderscreate "github.com/BawNer/welsip/benchmarks/welsipv10app/internal/gen/usecase/orders_create"
	ordersget "github.com/BawNer/welsip/benchmarks/welsipv10app/internal/gen/usecase/orders_get"
	ordersgetauth "github.com/BawNer/welsip/benchmarks/welsipv10app/internal/gen/usecase/orders_get_auth"
)

type (
	CreateInput = ports.OrdersCreateInput
	OrderItem   = domain.OrderItem
)

type benchStaticAuth struct {
	claims *gwanrt.Claims
}

func (a benchStaticAuth) Authenticate(r *http.Request) (*gwanrt.Claims, error) {
	if r.Header.Get("Authorization") != "Bearer bench-token" {
		return nil, gwanrt.ErrUnauthorized
	}
	return a.claims, nil
}

// NewHandler returns the compiled welsip/gwan v1.0.0 HTTP handler.
func NewHandler() http.Handler {
	return httpstd.NewMux(
		benchStaticAuth{claims: &gwanrt.Claims{Subject: "usr-42", Roles: []string{"user"}}},
		orderscreate.New(),
		ordersget.New(),
		ordersgetauth.New(),
	)
}

// ValidateCreate runs the compile-time generated input validator directly.
func ValidateCreate(in CreateInput) error {
	return in.Validate()
}
