package benchmarks

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BawNer/welsip/benchmarks/frameworks/chiapp"
	"github.com/BawNer/welsip/benchmarks/frameworks/ginapp"
	"github.com/BawNer/welsip/benchmarks/frameworks/kratosapp"
	"github.com/BawNer/welsip/benchmarks/frameworks/nethttp"
	"github.com/BawNer/welsip/benchmarks/frameworks/types"
	"github.com/BawNer/welsip/benchmarks/welsipapp"
	"github.com/BawNer/welsip/benchmarks/welsipv10app"
)

type frameworkEntry struct {
	name    string
	handler http.Handler
}

func allFrameworks() []frameworkEntry {
	return []frameworkEntry{
		{name: "nethttp", handler: nethttp.NewHandler()},
		{name: "welsip_v1_0", handler: welsipv10app.NewHandler()},
		{name: "welsip_v1_11_1", handler: welsipapp.NewHandler()},
		{name: "chi", handler: chiapp.NewHandler()},
		{name: "gin", handler: ginapp.NewHandler()},
		{name: "kratos", handler: kratosapp.NewHandler()},
	}
}

func authFrameworks() []frameworkEntry {
	return []frameworkEntry{
		{name: "nethttp", handler: nethttp.NewHandler()},
		{name: "welsip_v1_0", handler: welsipv10app.NewHandler()},
		{name: "welsip_v1_11_1", handler: welsipapp.NewHandler()},
	}
}

func TestHandlerParity(t *testing.T) {
	validBody := []byte(`{"user_id":"usr-42","email":"buyer@example.com","coupon":"SAVE10","status":"pending","items":[{"sku":"BOOK-1","qty":2,"price":1500},{"sku":"PEN-2","qty":3,"price":200}]}`)
	invalidBody := []byte(`{"user_id":"","email":"bad","coupon":"SAVE10","status":"x","items":[]}`)

	for _, fw := range allFrameworks() {
		t.Run(fw.name, func(t *testing.T) {
			// 1. GET /api/v1/orders/{id} -> 200
			req := httptest.NewRequest(http.MethodGet, "/api/v1/orders/ord-42", nil)
			rec := httptest.NewRecorder()
			fw.handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
			}
			var getOut types.GetOrderOutput
			if err := json.Unmarshal(rec.Body.Bytes(), &getOut); err != nil {
				t.Fatalf("GET decode: %v (body: %s)", err, rec.Body.String())
			}
			if getOut.Order == nil || getOut.Order.ID != "ord-42" || getOut.Order.Total != 3000 {
				t.Fatalf("GET unexpected output: %+v", getOut.Order)
			}

			// 2. POST /api/v1/orders (valid) -> 201
			req = httptest.NewRequest(http.MethodPost, "/api/v1/orders", bytes.NewReader(validBody))
			req.Header.Set("Content-Type", "application/json")
			rec = httptest.NewRecorder()
			fw.handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusCreated {
				t.Fatalf("POST valid status = %d, want %d (body: %s)", rec.Code, http.StatusCreated, rec.Body.String())
			}
			var createOut types.CreateOrderOutput
			if err := json.Unmarshal(rec.Body.Bytes(), &createOut); err != nil {
				t.Fatalf("POST valid decode: %v (body: %s)", err, rec.Body.String())
			}
			if createOut.OrderID != "ord-1" || createOut.Total != 3600 || createOut.Status != "pending" {
				t.Fatalf("POST valid unexpected output: %+v", createOut)
			}

			// 3. POST /api/v1/orders (invalid) -> 400
			req = httptest.NewRequest(http.MethodPost, "/api/v1/orders", bytes.NewReader(invalidBody))
			req.Header.Set("Content-Type", "application/json")
			rec = httptest.NewRecorder()
			fw.handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("POST invalid status = %d, want %d (body: %s)", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
		})
	}

	// Auth route parity between nethttp, welsip_v1_0, and welsip_v1_11_1
	for _, fw := range authFrameworks() {
		t.Run(fw.name+"_auth", func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/orders/ord-42", nil)
			rec := httptest.NewRecorder()
			fw.handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("GET auth unauthenticated = %d, want 401", rec.Code)
			}

			req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/orders/ord-42", nil)
			req.Header.Set("Authorization", "Bearer bench-token")
			rec = httptest.NewRecorder()
			fw.handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET auth status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
			}
			var out types.GetOrderOutput
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			if out.Order == nil || out.Order.ID != "ord-42" || out.Order.UserID != "usr-42" {
				t.Fatalf("unexpected auth output: %+v", out.Order)
			}
		})
	}
}
