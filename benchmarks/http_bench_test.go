package benchmarks

import (
	"bytes"
	"io"
	"net/http"
	"testing"
)

type discardResponseWriter struct {
	header http.Header
	code   int
}

func newDiscardResponseWriter() *discardResponseWriter {
	return &discardResponseWriter{
		header: make(http.Header, 4),
	}
}

func (w *discardResponseWriter) Header() http.Header {
	return w.header
}

func (w *discardResponseWriter) Write(p []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return len(p), nil
}

func (w *discardResponseWriter) WriteHeader(statusCode int) {
	w.code = statusCode
}

func (w *discardResponseWriter) Reset() {
	clear(w.header)
	w.code = 0
}

var (
	validOrderJSON   = []byte(`{"user_id":"usr-42","email":"buyer@example.com","coupon":"SAVE10","status":"pending","items":[{"sku":"BOOK-1","qty":2,"price":1500},{"sku":"PEN-2","qty":3,"price":200}]}`)
	invalidOrderJSON = []byte(`{"user_id":"","email":"bad","coupon":"SAVE10","status":"x","items":[]}`)
)

func BenchmarkHTTP_GetOrder(b *testing.B) {
	for _, fw := range allFrameworks() {
		b.Run(fw.name, func(b *testing.B) {
			req, err := http.NewRequest(http.MethodGet, "http://example.com/api/v1/orders/ord-42", nil)
			if err != nil {
				b.Fatal(err)
			}
			w := newDiscardResponseWriter()
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				w.Reset()
				fw.handler.ServeHTTP(w, req)
				if w.code != http.StatusOK {
					b.Fatalf("status = %d, want 200", w.code)
				}
			}
		})
	}
}

func BenchmarkHTTP_CreateOrder_Valid(b *testing.B) {
	for _, fw := range allFrameworks() {
		b.Run(fw.name, func(b *testing.B) {
			reader := bytes.NewReader(validOrderJSON)
			req, err := http.NewRequest(http.MethodPost, "http://example.com/api/v1/orders", io.NopCloser(reader))
			if err != nil {
				b.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			w := newDiscardResponseWriter()
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				w.Reset()
				reader.Reset(validOrderJSON)
				req.Body = io.NopCloser(reader)
				fw.handler.ServeHTTP(w, req)
				if w.code != http.StatusCreated {
					b.Fatalf("status = %d, want 201", w.code)
				}
			}
		})
	}
}

func BenchmarkHTTP_CreateOrder_Valid_Parallel(b *testing.B) {
	for _, fw := range allFrameworks() {
		b.Run(fw.name, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				reader := bytes.NewReader(validOrderJSON)
				req, err := http.NewRequest(http.MethodPost, "http://example.com/api/v1/orders", io.NopCloser(reader))
				if err != nil {
					b.Fatal(err)
				}
				req.Header.Set("Content-Type", "application/json")
				w := newDiscardResponseWriter()
				for pb.Next() {
					w.Reset()
					reader.Reset(validOrderJSON)
					req.Body = io.NopCloser(reader)
					fw.handler.ServeHTTP(w, req)
					if w.code != http.StatusCreated {
						b.Fatalf("status = %d, want 201", w.code)
					}
				}
			})
		})
	}
}

func BenchmarkHTTP_CreateOrder_Invalid(b *testing.B) {
	for _, fw := range allFrameworks() {
		b.Run(fw.name, func(b *testing.B) {
			reader := bytes.NewReader(invalidOrderJSON)
			req, err := http.NewRequest(http.MethodPost, "http://example.com/api/v1/orders", io.NopCloser(reader))
			if err != nil {
				b.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			w := newDiscardResponseWriter()
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				w.Reset()
				reader.Reset(invalidOrderJSON)
				req.Body = io.NopCloser(reader)
				fw.handler.ServeHTTP(w, req)
				if w.code != http.StatusBadRequest {
					b.Fatalf("status = %d, want 400", w.code)
				}
			}
		})
	}
}

func BenchmarkHTTP_GetOrder_Auth(b *testing.B) {
	for _, fw := range []frameworkEntry{
		{name: "nethttp", handler: allFrameworks()[0].handler},
		{name: "welsip", handler: allFrameworks()[1].handler},
	} {
		b.Run(fw.name, func(b *testing.B) {
			req, err := http.NewRequest(http.MethodGet, "http://example.com/api/v1/auth/orders/ord-42", nil)
			if err != nil {
				b.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer bench-token")
			w := newDiscardResponseWriter()
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				w.Reset()
				fw.handler.ServeHTTP(w, req)
				if w.code != http.StatusOK {
					b.Fatalf("status = %d, want 200", w.code)
				}
			}
		})
	}
}
