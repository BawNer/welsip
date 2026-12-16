package welsiprt

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestJSONScannerRFC8259(t *testing.T) {
	raw := []byte(`{
		"str": "hello \"world\" \u0041 \uD83D\uDE00 \n\t\\/",
		"int": -42,
		"min64": -9223372036854775808,
		"uint": 18446744073709551615,
		"flt": 3.25e-2,
		"flag": true,
		"unknown": {"nested": [1, true, null, "ok", {"deep": false}]},
		"arr": ["a", "b"]
	}`)
	sc := JSONScanner{Data: raw}
	isNull, err := sc.BeginObject()
	if err != nil || isNull {
		t.Fatalf("BeginObject = (%v, %v)", isNull, err)
	}
	first := true
	seen := map[string]bool{}
	for {
		key, ok, err := sc.NextKey(&first)
		if err != nil {
			t.Fatalf("NextKey err: %v", err)
		}
		if !ok {
			break
		}
		k := string(key)
		seen[k] = true
		switch k {
		case "str":
			s, err := sc.ReadString()
			if err != nil || s != "hello \"world\" A 😀 \n\t\\/" {
				t.Fatalf("ReadString = %q, err=%v", s, err)
			}
		case "int":
			n, err := sc.ReadInt64()
			if err != nil || n != -42 {
				t.Fatalf("ReadInt64 = %d, err=%v", n, err)
			}
		case "min64":
			n, err := sc.ReadInt64()
			if err != nil || n != math.MinInt64 {
				t.Fatalf("ReadInt64 min = %d, err=%v", n, err)
			}
		case "uint":
			u, err := sc.ReadUint64()
			if err != nil || u != math.MaxUint64 {
				t.Fatalf("ReadUint64 = %d, err=%v", u, err)
			}
		case "flt":
			f, err := sc.ReadFloat64()
			if err != nil || math.Abs(f-0.0325) > 1e-12 {
				t.Fatalf("ReadFloat64 = %v, err=%v", f, err)
			}
		case "flag":
			b, err := sc.ReadBool()
			if err != nil || !b {
				t.Fatalf("ReadBool = %v, err=%v", b, err)
			}
		case "arr":
			anull, err := sc.BeginArray()
			if err != nil || anull {
				t.Fatalf("BeginArray = (%v, %v)", anull, err)
			}
			var got []string
			af := true
			for {
				more, err := sc.NextElem(&af)
				if err != nil {
					t.Fatal(err)
				}
				if !more {
					break
				}
				s, err := sc.ReadString()
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, s)
			}
			if len(got) != 2 || got[0] != "a" || got[1] != "b" {
				t.Fatalf("unexpected arr: %v", got)
			}
		default:
			if err := sc.SkipValue(); err != nil {
				t.Fatalf("SkipValue %s: %v", k, err)
			}
		}
	}
	if err := sc.Finish(); err != nil {
		t.Fatalf("Finish err: %v", err)
	}
	if len(seen) != 8 {
		t.Fatalf("expected 8 keys, got %v", seen)
	}

	// Nesting depth guard
	deep := strings.Repeat("[", 520) + strings.Repeat("]", 520)
	scDeep := JSONScanner{Data: []byte(deep)}
	if err := scDeep.SkipValue(); err == nil || !strings.Contains(err.Error(), "depth") {
		t.Fatalf("expected depth error, got %v", err)
	}

	// Reject leading zero / fractional int / control byte / trailing data / trailing comma
	for _, bad := range []struct {
		name string
		fn   func() error
	}{
		{"leading zero int", func() error { s := JSONScanner{Data: []byte("01")}; _, e := s.ReadInt64(); return e }},
		{"float as int", func() error { s := JSONScanner{Data: []byte("1.5")}; _, e := s.ReadInt64(); return e }},
		{"int64 overflow", func() error { s := JSONScanner{Data: []byte("9223372036854775808")}; _, e := s.ReadInt64(); return e }},
		{"control byte in str", func() error { s := JSONScanner{Data: []byte("\"a\nb\"")}; _, e := s.ReadString(); return e }},
		{"trailing garbage", func() error { s := JSONScanner{Data: []byte("  123")}; return s.Finish() }},
		{"trailing comma obj", func() error {
			s := JSONScanner{Data: []byte(`{"a":1,}`)}
			_, _ = s.BeginObject()
			first := true
			_, _, _ = s.NextKey(&first)
			_ = s.SkipValue()
			_, _, err := s.NextKey(&first)
			return err
		}},
	} {
		if err := bad.fn(); err == nil {
			t.Fatalf("%s: expected error, got nil", bad.name)
		}
	}
}

type sampleBytesDTO struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func (d *sampleBytesDTO) UnmarshalJSONBytes(data []byte) error {
	sc := JSONScanner{Data: data}
	isNull, err := sc.BeginObject()
	if err != nil || isNull {
		return err
	}
	first := true
	for {
		k, ok, err := sc.NextKey(&first)
		if err != nil || !ok {
			return err
		}
		switch {
		case string(k) == "name" || strings.EqualFold(string(k), "name"):
			if !sc.ConsumeNull() {
				s, err := sc.ReadString()
				if err != nil {
					return err
				}
				d.Name = s
			}
		case string(k) == "count" || strings.EqualFold(string(k), "count"):
			if !sc.ConsumeNull() {
				n, err := sc.ReadInt64()
				if err != nil {
					return err
				}
				d.Count = int(n)
			}
		default:
			if err := sc.SkipValue(); err != nil {
				return err
			}
		}
	}
}

func TestDecodeJSONPooledLimits(t *testing.T) {
	var dto sampleBytesDTO
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"NAME":"welsip","Count":7,"extra":[1,2]}`))
	if err := DecodeJSONWithLimit(httptest.NewRecorder(), req, &dto, 1024); err != nil {
		t.Fatalf("DecodeJSONWithLimit: %v", err)
	}
	if dto.Name != "welsip" || dto.Count != 7 {
		t.Fatalf("unexpected dto: %+v", dto)
	}

	// Empty body required -> ErrInvalidJSON; optional -> nil
	reqEmpty := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("   "))
	if err := DecodeJSONWithLimit(httptest.NewRecorder(), reqEmpty, &dto, 1024); !errors.Is(err, ErrInvalidJSON) {
		t.Fatalf("expected ErrInvalidJSON on empty body, got %v", err)
	}
	reqOpt := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader("   "))
	if err := DecodeJSONOptionalWithLimit(httptest.NewRecorder(), reqOpt, &dto, 1024); err != nil {
		t.Fatalf("expected nil on optional empty body, got %v", err)
	}

	// Body exceeding maxBytes -> ErrBodyTooLarge
	reqBig := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"`+strings.Repeat("x", 100)+`"}`))
	if err := DecodeJSONWithLimit(httptest.NewRecorder(), reqBig, &dto, 32); !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("expected ErrBodyTooLarge, got %v", err)
	}
}

func TestPreencodedDomainErrorAndEnvelopeParity(t *testing.T) {
	de := NewDomainError("ERR_GONE", "resource is gone", http.StatusGone)
	rec := httptest.NewRecorder()
	DefaultErrorWriter(rec, nil, de)
	if rec.Code != http.StatusGone {
		t.Fatalf("status = %d, want 410", rec.Code)
	}
	wantEnv := errorEnvelope{Error: http.StatusText(http.StatusGone), Code: "ERR_GONE", Message: "resource is gone"}
	wantBytes, _ := json.Marshal(wantEnv)
	if strings.TrimSpace(rec.Body.String()) != string(wantBytes) {
		t.Fatalf("preencoded mismatch:\n got: %s\nwant: %s", rec.Body.String(), wantBytes)
	}

	// Mutating via WithMessage/WithField must invalidate preencoded cache
	de2 := de.WithMessage("custom msg").WithField("b", "2").WithField("a", "1")
	rec2 := httptest.NewRecorder()
	DefaultErrorWriter(rec2, nil, de2)
	want2, _ := json.Marshal(errorEnvelope{
		Error:   http.StatusText(http.StatusGone),
		Code:    "ERR_GONE",
		Fields:  map[string]string{"a": "1", "b": "2"},
		Message: "custom msg",
	})
	if strings.TrimSpace(rec2.Body.String()) != string(want2) {
		t.Fatalf("mutated error mismatch:\n got: %s\nwant: %s", rec2.Body.String(), want2)
	}
}

type zeroChecker struct{ empty bool }

func (z zeroChecker) IsZero() bool { return z.empty }

func TestIsEmptyWithoutReflect(t *testing.T) {
	var zeroArr [16]byte
	nonZeroArr := [16]byte{1}
	if !IsEmpty(zeroArr) || IsEmpty(nonZeroArr) {
		t.Fatal("failed [16]byte zero check")
	}
	if !IsEmpty(time.Time{}) || IsEmpty(time.Now()) {
		t.Fatal("failed time.Time zero check")
	}
	if !IsEmpty(zeroChecker{empty: true}) || IsEmpty(zeroChecker{empty: false}) {
		t.Fatal("failed IsZero interface check")
	}
	// Non-comparable struct must not panic
	type nonComp struct{ s []int }
	if IsEmpty(nonComp{s: []int{1}}) {
		t.Fatal("expected false for non-comparable slice struct")
	}
}

func TestRequestIDUniquenessAndPooledMiddlewares(t *testing.T) {
	const workers = 16
	const perWorker = 50
	var mu sync.Mutex
	seen := make(map[string]bool, workers*perWorker)

	h := RequestIDMiddleware(AccessLogMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rid := RequestIDFromCtx(r.Context())
		if len(rid) != 32 {
			t.Errorf("unexpected request id length %d (%q)", len(rid), rid)
		}
		mu.Lock()
		if seen[rid] {
			t.Errorf("duplicate request id %q", rid)
		}
		seen[rid] = true
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})))

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < perWorker; j++ {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
			}
		}()
	}
	wg.Wait()
	if len(seen) != workers*perWorker {
		t.Fatalf("expected %d unique request IDs, got %d", workers*perWorker, len(seen))
	}

	var segs [4]string
	if n := SplitPathSegments("/api/v1/guilds/g1/channels/c2", segs[:]); n <= 4 {
		t.Fatalf("expected overflow indicator >4, got %d", n)
	}
	if n := SplitPathSegments("/api/v1/orders", segs[:]); n != 3 || segs[0] != "api" || segs[2] != "orders" {
		t.Fatalf("unexpected split: n=%d segs=%v", n, segs)
	}
}
