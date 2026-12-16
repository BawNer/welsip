package nethttp

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/BawNer/welsip/benchmarks/frameworks/types"
)

type claimsCtxKey struct{}

const defaultMaxBodyBytes int64 = 4 << 20

// NewHandler returns a pure stdlib net/http handler for baseline comparison.
func NewHandler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/v1/orders", func(w http.ResponseWriter, r *http.Request) {
		if r.Body == nil {
			writeJSON(w, http.StatusBadRequest, types.ErrorResponse{Error: "Bad Request", Message: "request body is required"})
			return
		}
		var in types.CreateOrderInput
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, defaultMaxBodyBytes))
		if err := dec.Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, types.ErrorResponse{Error: "Bad Request", Message: err.Error()})
			return
		}
		if err := types.ValidateHandwritten(in); err != nil {
			writeJSON(w, http.StatusBadRequest, types.ErrorResponse{Error: "Bad Request", Message: err.Error()})
			return
		}
		out := types.ComputeCreateOrder(in)
		writeJSON(w, http.StatusCreated, out)
	})

	mux.HandleFunc("GET /api/v1/orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if strings.TrimSpace(id) == "" {
			writeJSON(w, http.StatusBadRequest, types.ErrorResponse{Error: "Bad Request", Message: "id is required"})
			return
		}
		out := types.GetOrderByID(id)
		writeJSON(w, http.StatusOK, out)
	})

	mux.HandleFunc("GET /api/v1/auth/orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer bench-token" {
			writeJSON(w, http.StatusUnauthorized, types.ErrorResponse{Error: "Unauthorized", Message: "authentication required"})
			return
		}
		ctx := context.WithValue(r.Context(), claimsCtxKey{}, "usr-42")
		id := r.PathValue("id")
		if strings.TrimSpace(id) == "" {
			writeJSON(w, http.StatusBadRequest, types.ErrorResponse{Error: "Bad Request", Message: "id is required"})
			return
		}
		sub, _ := ctx.Value(claimsCtxKey{}).(string)
		out := types.GetOrderByID(id)
		out.Order.UserID = sub
		writeJSON(w, http.StatusOK, out)
	})

	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
