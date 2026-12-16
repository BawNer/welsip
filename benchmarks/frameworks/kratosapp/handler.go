package kratosapp

import (
	"context"
	"net/http"
	"strings"

	"github.com/BawNer/welsip/benchmarks/frameworks/types"
	kerrors "github.com/go-kratos/kratos/v2/errors"
	khttp "github.com/go-kratos/kratos/v2/transport/http"
	"github.com/go-playground/validator/v10"
)

var sharedValidator = validator.New(validator.WithRequiredStructEnabled())

// NewHandler returns a go-kratos v2 HTTP server handler (no logging middleware for parity).
func NewHandler() http.Handler {
	srv := khttp.NewServer()
	r := srv.Route("/")
	v := sharedValidator

	r.POST("/api/v1/orders", func(ctx khttp.Context) error {
		var in types.CreateOrderInput
		if err := ctx.Bind(&in); err != nil {
			return kerrors.BadRequest("INVALID_JSON", err.Error())
		}
		khttp.SetOperation(ctx, "/orders.v1.OrdersService/CreateOrder")
		h := ctx.Middleware(func(c context.Context, req any) (any, error) {
			input := req.(*types.CreateOrderInput)
			if err := v.Struct(input); err != nil {
				return nil, kerrors.BadRequest("VALIDATION_ERROR", err.Error())
			}
			return types.ComputeCreateOrder(*input), nil
		})
		out, err := h(ctx, &in)
		if err != nil {
			return err
		}
		return ctx.Result(http.StatusCreated, out)
	})

	r.GET("/api/v1/orders/{id}", func(ctx khttp.Context) error {
		id := ctx.Vars().Get("id")
		khttp.SetOperation(ctx, "/orders.v1.OrdersService/GetOrder")
		h := ctx.Middleware(func(c context.Context, req any) (any, error) {
			orderID := req.(string)
			if strings.TrimSpace(orderID) == "" {
				return nil, kerrors.BadRequest("VALIDATION_ERROR", "id is required")
			}
			return types.GetOrderByID(orderID), nil
		})
		out, err := h(ctx, id)
		if err != nil {
			return err
		}
		return ctx.Result(http.StatusOK, out)
	})

	return srv
}
