package chiapp

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/BawNer/welsip/benchmarks/frameworks/types"
	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"
)

const defaultMaxBodyBytes int64 = 4 << 20

var sharedValidator = NewValidator()

// NewValidator returns a configured go-playground/validator instance.
func NewValidator() *validator.Validate {
	return validator.New(validator.WithRequiredStructEnabled())
}

// Validate runs go-playground/validator on CreateOrderInput.
func Validate(in types.CreateOrderInput) error {
	return sharedValidator.Struct(in)
}

// NewHandler returns a chi v5 HTTP handler with go-playground/validator.
func NewHandler() http.Handler {
	r := chi.NewRouter()
	v := sharedValidator

	r.Post("/api/v1/orders", func(w http.ResponseWriter, r *http.Request) {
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
		if err := v.Struct(in); err != nil {
			writeJSON(w, http.StatusBadRequest, types.ErrorResponse{Error: "Bad Request", Message: err.Error()})
			return
		}
		out := types.ComputeCreateOrder(in)
		writeJSON(w, http.StatusCreated, out)
	})

	r.Get("/api/v1/orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if strings.TrimSpace(id) == "" {
			writeJSON(w, http.StatusBadRequest, types.ErrorResponse{Error: "Bad Request", Message: "id is required"})
			return
		}
		out := types.GetOrderByID(id)
		writeJSON(w, http.StatusOK, out)
	})

	return r
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
