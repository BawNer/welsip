package welsipapp

import (
	"net/http"

	"github.com/BawNer/welsip/benchmarks/welsipapp/internal/gen/adapters/httpstd"
	"github.com/BawNer/welsip/benchmarks/welsipapp/internal/gen/domain"
	"github.com/BawNer/welsip/benchmarks/welsipapp/internal/gen/ports"
	orderscreate "github.com/BawNer/welsip/benchmarks/welsipapp/internal/gen/usecase/orders_create"
	ordersget "github.com/BawNer/welsip/benchmarks/welsipapp/internal/gen/usecase/orders_get"
	"github.com/BawNer/welsip/runtime/welsiprt"
)

type (
	CreateInput = ports.OrdersCreateInput
	OrderItem   = domain.OrderItem
)

// NewHandler returns the compiled welsip HTTP handler with internal routes disabled for parity.
func NewHandler() http.Handler {
	return httpstd.NewMuxWithConfig(
		welsiprt.HTTPMuxConfig{DisableInternalRoutes: true},
		orderscreate.New(),
		ordersget.New(),
	)
}

// ValidateCreate runs the compile-time generated input validator directly.
func ValidateCreate(in CreateInput) error {
	return in.Validate()
}
