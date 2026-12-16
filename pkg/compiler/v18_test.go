package compiler

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestV18ComponentsEndToEndAndAutoValidation(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	writeTestFile(t, filepath.Join(tmp, "go.mod"), "module v18app\n\ngo 1.24\n\nrequire github.com/BawNer/welsip v0.0.0\n\nreplace github.com/BawNer/welsip => "+filepath.ToSlash(repoRoot)+"\n")
	writeTestFile(t, filepath.Join(tmp, "welsip.json"), `{
  "module": "v18app",
  "edition": "2026",
  "plugins": ["httpstd", "memstore"],
  "lint": {
    "disable": ["missing-test"]
  }
}`)

	writeTestFile(t, filepath.Join(tmp, "domain/coupon.wsp"), `
<entity name="Coupon">
  Code    string
  Percent int
</entity>

<errors>
  ErrInvalidCoupon = "invalid coupon" @http(400)
</errors>
`)

	// Component leaf B: declares <store>, uses @normalize + @required, and @cache.
	writeTestFile(t, filepath.Join(tmp, "components/pricing/lookup_coupon.wsp"), `
<store port="CouponsRepo" entity="domain.Coupon" key="Code" />

<contract>
  input {
    Code string @normalize("trim,upper") @validate("required")
  }
  output {
    Percent int
    Valid   bool
  }
</contract>

<usecase>
  coupons := inject[ports.CouponsRepo]()

  @cache(ttl="1m", key="in.Code")
  async func Execute(in Input) (Output, error) {
    if in.Code == "SAVE10" {
      return Output{Percent: 10, Valid: true}, nil
    }
    c := coupons.GetByID(in.Code)?
    if c == nil {
      return Output{Percent: 0, Valid: false}, nil
    }
    return Output{Percent: c.Percent, Valid: true}, nil
  }
</usecase>

<test>
  func TestLookupCouponNormalizesAndValidates(t *testing.T) {
    comp := New(welsiprt.NewMemoryCache(), &mocks.MockCouponsRepo{})
    out, err := comp.Execute(context.Background(), Input{Code: "  save10  "})
    if err != nil || !out.Valid || out.Percent != 10 {
      t.Fatalf("unexpected lookup out=%+v err=%v", out, err)
    }
    if _, err := comp.Execute(context.Background(), Input{Code: "   "}); err == nil {
      t.Fatal("expected validation error for blank normalized code")
    }
  }
</test>
`)

	// Component A -> Component B (DAG composition + @tx + @validate("min=1")).
	writeTestFile(t, filepath.Join(tmp, "components/pricing/quote.wsp"), `
<contract>
  input {
    Amount int64  @validate("min=1")
    Code   string @normalize("trim")
  }
  output {
    Discount int64
    Final    int64
  }
</contract>

<usecase>
  coupons := inject[ports.PricingLookupCouponComponent]()

  @tx
  async func Execute(in Input) (Output, error) {
    disc := int64(0)
    if in.Code != "" {
      res := coupons.Execute(ports.PricingLookupCouponInput{Code: in.Code})?
      if res.Valid {
        disc = in.Amount * int64(res.Percent) / 100
      }
    }
    return Output{Discount: disc, Final: in.Amount - disc}, nil
  }
</usecase>
`)

	// Unused component must still compile cleanly with zero unused-variable errors.
	writeTestFile(t, filepath.Join(tmp, "components/unused/idle.wsp"), `
<contract>
  input {}
  output {
    OK bool
  }
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) {
    return Output{OK: true}, nil
  }
</usecase>
`)

	// Feature injects PricingQuoteComponent.
	writeTestFile(t, filepath.Join(tmp, "features/checkout/preview.wsp"), `
<route method="POST" path="/checkout/preview" status="200" />

<contract>
  input {
    Amount int64 @validate("min=1")
    Code   string
  }
  output {
    Discount int64
    Final    int64
  }
</contract>

<usecase>
  pricing := inject[ports.PricingQuoteComponent]()

  async func Execute(in Input) (Output, error) {
    q := pricing.Execute(ports.PricingQuoteInput{Amount: in.Amount, Code: in.Code})?
    return Output{Discount: q.Discount, Final: q.Final}, nil
  }
</usecase>
`)

	res, err := Compile(tmp)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}

	byPath := map[string]string{}
	for _, f := range res.Files {
		byPath[f.RelPath] = f.Content
	}
	for _, expected := range []string{
		"internal/gen/ports/components.go",
		"internal/gen/components/pricing_lookup_coupon/component.go",
		"internal/gen/components/pricing_lookup_coupon/component_test.go",
		"internal/gen/components/pricing_quote/component.go",
		"internal/gen/di/wire_gen.go",
	} {
		if _, ok := byPath[expected]; !ok {
			t.Fatalf("missing generated file %s", expected)
		}
	}

	mocksCode := byPath["internal/gen/mocks/mocks_gen.go"]
	if !strings.Contains(mocksCode, "type MockPricingQuoteComponent struct") ||
		!strings.Contains(mocksCode, "type MockPricingLookupCouponComponent struct") {
		t.Fatalf("expected auto-generated component mocks in mocks_gen.go")
	}

	wire := byPath["internal/gen/di/wire_gen.go"]
	idxLookup := strings.Index(wire, "pricingLookupCouponComp = cmp_pricing_lookup_coupon.New")
	idxQuote := strings.Index(wire, "pricingQuoteComp = cmp_pricing_quote.New")
	if idxLookup < 0 || idxQuote < 0 || idxLookup > idxQuote {
		t.Fatalf("expected topological component init order (lookup before quote):\n%s", wire)
	}
	if !strings.Contains(wire, "func WithPricingQuoteComponent(v ports.PricingQuoteComponent) AppOption") {
		t.Fatalf("expected di.WithPricingQuoteComponent override option")
	}

	writeTestFile(t, filepath.Join(tmp, "v18_runtime_test.go"), `package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BawNer/welsip/runtime/welsiprt"
	"v18app/internal/gen/components/pricing_quote"
	"v18app/internal/gen/di"
	"v18app/internal/gen/mocks"
	"v18app/internal/gen/ports"
)

func TestV18ComponentsRuntimeAndOverrides(t *testing.T) {
	// 1. Real DAG composition: POST /checkout/preview -> Quote -> LookupCoupon
	app := di.BuildApp(di.WithoutDefaultMiddleware(), di.WithoutInternalRoutes())
	req := httptest.NewRequest(http.MethodPost, "/checkout/preview", strings.NewReader("{\"amount\":1000,\"code\":\"  save10 \"}"))
	rec := httptest.NewRecorder()
	app.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "\"final\":900") {
		t.Fatalf("expected 200 with final=900, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Direct component Execute enforces Normalize() and Validate() automatically
	comp := pricing_quote.New(welsiprt.NoopTxManager{}, &mocks.MockPricingLookupCouponComponent{})
	_, err := comp.Execute(context.Background(), ports.PricingQuoteInput{Amount: 0})
	var ve *welsiprt.ValidationError
	if !errors.As(err, &ve) || ve.Fields["amount"] == "" {
		t.Fatalf("expected ValidationError for invalid component input, got %v", err)
	}

	// 3. Integration override via di.WithPricingQuoteComponent(...)
	stub := &mocks.MockPricingQuoteComponent{
		ExecuteFunc: func(ctx context.Context, in ports.PricingQuoteInput) (ports.PricingQuoteOutput, error) {
			return ports.PricingQuoteOutput{Discount: 500, Final: 500}, nil
		},
	}
	overridden := di.BuildApp(
		di.WithoutDefaultMiddleware(),
		di.WithoutInternalRoutes(),
		di.WithPricingQuoteComponent(stub),
	)
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/checkout/preview", strings.NewReader("{\"amount\":1000}"))
	overridden.Handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), "\"final\":500") || stub.ExecuteCalls != 1 {
		t.Fatalf("expected overridden component response final=500, got %d: %s (calls=%d)",
			rec2.Code, rec2.Body.String(), stub.ExecuteCalls)
	}
}
`)

	testCmd := exec.Command("go", "test", "-race", "./...")
	testCmd.Dir = tmp
	if out, err := testCmd.CombinedOutput(); err != nil {
		t.Fatalf("go test -race ./... in compiled v18 project failed: %v\n%s", err, string(out))
	}
}

func TestV18ComponentsGroupedLayout(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	writeTestFile(t, filepath.Join(tmp, "go.mod"), "module v18grouped\n\ngo 1.24\n\nrequire github.com/BawNer/welsip v0.0.0\n\nreplace github.com/BawNer/welsip => "+filepath.ToSlash(repoRoot)+"\n")
	writeTestFile(t, filepath.Join(tmp, "welsip.json"), `{
  "module": "v18grouped",
  "edition": "2026",
  "plugins": ["httpstd"],
  "codegen": {
    "usecaseLayout": "grouped"
  }
}`)

	writeTestFile(t, filepath.Join(tmp, "components/pricing/tax.wsp"), `
<contract>
  input {
    Amount int64
  }
  output {
    Tax int64
  }
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) {
    return Output{Tax: in.Amount / 10}, nil
  }
</usecase>
`)
	writeTestFile(t, filepath.Join(tmp, "components/pricing/total.wsp"), `
<contract>
  input {
    Amount int64
  }
  output {
    Total int64
  }
</contract>
<usecase>
  tax := inject[ports.PricingTaxComponent]()
  async func Execute(in Input) (Output, error) {
    t := tax.Execute(ports.PricingTaxInput{Amount: in.Amount})?
    return Output{Total: in.Amount + t.Tax}, nil
  }
</usecase>
`)
	writeTestFile(t, filepath.Join(tmp, "features/orders/quote.wsp"), `
<route method="POST" path="/orders/quote" status="200" />
<contract>
  input {
    Amount int64
  }
  output {
    Total int64
  }
</contract>
<usecase>
  total := inject[ports.PricingTotalComponent]()
  async func Execute(in Input) (Output, error) {
    res := total.Execute(ports.PricingTotalInput{Amount: in.Amount})?
    return Output{Total: res.Total}, nil
  }
</usecase>
`)

	res, err := Compile(tmp)
	if err != nil {
		t.Fatalf("Compile grouped components failed: %v", err)
	}
	byPath := map[string]bool{}
	for _, f := range res.Files {
		byPath[f.RelPath] = true
	}
	for _, p := range []string{
		"internal/gen/components/pricing/pricing_tax.go",
		"internal/gen/components/pricing/pricing_total.go",
		"internal/gen/usecase/orders/orders_quote.go",
	} {
		if !byPath[p] {
			t.Fatalf("expected grouped output file %s", p)
		}
	}

	buildCmd := exec.Command("go", "build", "./...")
	buildCmd.Dir = tmp
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ./... failed in grouped layout: %v\n%s", err, string(out))
	}
}

func TestV18ComponentGuardrails(t *testing.T) {
	setup := func(t *testing.T, files map[string]string) string {
		t.Helper()
		tmp := t.TempDir()
		writeTestFile(t, filepath.Join(tmp, "welsip.json"), `{"module":"guardapp","plugins":["httpstd"]}`)
		for rel, content := range files {
			writeTestFile(t, filepath.Join(tmp, rel), content)
		}
		return tmp
	}

	t.Run("forbidden entrypoint block in components", func(t *testing.T) {
		for _, tag := range []string{
			`<route method="GET" path="/x" />`,
			`<rpc service="S" method="M" />`,
			`<cron every="1m" />`,
			`<subscribe topic="ev" />`,
			`<entity name="E">ID string</entity>`,
			`<errors>ErrX = "x" @http(400)</errors>`,
			`<domain>func X() {}</domain>`,
		} {
			dir := setup(t, map[string]string{
				"components/bad/step.wsp": tag + "\n<usecase>\nfunc Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }\n</usecase>\n",
			})
			_, err := Compile(dir)
			if err == nil || !strings.Contains(err.Error(), "not allowed in components/") {
				t.Fatalf("expected forbidden block error for %s, got %v", tag, err)
			}
		}
	})

	t.Run("forbidden @from in component contract", func(t *testing.T) {
		dir := setup(t, map[string]string{
			"components/bad/step.wsp": `
<contract>
  input {
    ID string @from("path.id")
  }
  output {}
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>
`,
		})
		_, err := Compile(dir)
		if err == nil || !strings.Contains(err.Error(), "not allowed in components/") {
			t.Fatalf("expected @from error in component, got %v", err)
		}
	})

	t.Run("circular component dependency A -> B -> A", func(t *testing.T) {
		dir := setup(t, map[string]string{
			"components/cycles/a.wsp": `
<contract>
  input {}
  output {}
</contract>
<usecase>
  b := inject[ports.CyclesBComponent]()
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>
`,
			"components/cycles/b.wsp": `
<contract>
  input {}
  output {}
</contract>
<usecase>
  a := inject[ports.CyclesAComponent]()
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>
`,
		})
		_, err := Compile(dir)
		if err == nil || !strings.Contains(err.Error(), "circular component dependency") || !strings.Contains(err.Error(), "ports.CyclesAComponent -> ports.CyclesBComponent -> ports.CyclesAComponent") {
			t.Fatalf("expected exact cycle trace, got %v", err)
		}
	})

	t.Run("self-referencing component A -> A", func(t *testing.T) {
		dir := setup(t, map[string]string{
			"components/cycles/self.wsp": `
<contract>
  input {}
  output {}
</contract>
<usecase>
  self := inject[ports.CyclesSelfComponent]()
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>
`,
		})
		_, err := Compile(dir)
		if err == nil || !strings.Contains(err.Error(), "circular component dependency") {
			t.Fatalf("expected self-cycle error, got %v", err)
		}
	})

	t.Run("component cannot inject feature", func(t *testing.T) {
		dir := setup(t, map[string]string{
			"features/orders/create.wsp": `
<route method="POST" path="/orders" />
<contract>
  input {}
  output {}
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>
`,
			"components/orders/helper.wsp": `
<contract>
  input {}
  output {}
</contract>
<usecase>
  f := inject[ports.OrdersCreateUseCase]()
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>
`,
		})
		_, err := Compile(dir)
		if err == nil || !strings.Contains(err.Error(), "cannot inject feature") {
			t.Fatalf("expected component->feature violation error, got %v", err)
		}
	})

	t.Run("feature cannot inject feature directly", func(t *testing.T) {
		dir := setup(t, map[string]string{
			"features/orders/create.wsp": `
<route method="POST" path="/orders" />
<contract>
  input {}
  output {}
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>
`,
			"features/orders/retry.wsp": `
<route method="POST" path="/orders/retry" />
<contract>
  input {}
  output {}
</contract>
<usecase>
  f := inject[ports.OrdersCreateUseCase]()
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>
`,
		})
		_, err := Compile(dir)
		if err == nil || !strings.Contains(err.Error(), "components/") {
			t.Fatalf("expected feature->feature violation pointing to components/, got %v", err)
		}
	})

	t.Run("name collision between component and feature", func(t *testing.T) {
		dir := setup(t, map[string]string{
			"features/orders/create.wsp": `
<route method="POST" path="/orders" />
<contract>
  input {}
  output {}
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>
`,
			"components/orders/create.wsp": `
<contract>
  input {}
  output {}
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>
`,
		})
		_, err := Compile(dir)
		if err == nil || !strings.Contains(err.Error(), "name collision") {
			t.Fatalf("expected name collision error, got %v", err)
		}
	})
}
