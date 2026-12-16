package ir

import (
	"testing"

	"github.com/BawNer/gwan/pkg/sfc"
)

func TestParseEntityErrorsContractRouteStore(t *testing.T) {
	src := `
<entity name="Order">
  ID        string
  UserID    string
  Total     int64
  CreatedAt time.Time
</entity>

<errors>
  ErrEmptyItems    = "order must have items" @http(400)
  ErrOrderNotFound = "order not found"       @http(404)
</errors>

<route method="post" path="/api/v1/orders" status="201" />

<store port="OrdersRepo" entity="domain.Order" key="ID" />

<contract>
  input {
    UserID string       @validate("required") @from("header.x-user-id")
    Items  []OrderItem  @validate("min=1")
    Custom string       @json("custom_field")
  }

  output {
    OrderID string
    Total   int64
  }
</contract>
`
	doc, err := sfc.Parse("order.gwan", src)
	if err != nil {
		t.Fatalf("sfc.Parse failed: %v", err)
	}

	entBlk, _ := doc.FirstBlock("entity")
	ent, err := ParseEntity("order.gwan", entBlk)
	if err != nil {
		t.Fatalf("ParseEntity failed: %v", err)
	}
	if ent.Name != "Order" || len(ent.Fields) != 4 || len(ent.Imports) != 1 || ent.Imports[0] != "time" {
		t.Fatalf("unexpected entity: %+v", ent)
	}
	if ent.Fields[1].JSONName != "user_id" {
		t.Fatalf("expected snake_case json name 'user_id', got %q", ent.Fields[1].JSONName)
	}

	errBlk, _ := doc.FirstBlock("errors")
	errs, err := ParseErrors("order.gwan", errBlk)
	if err != nil {
		t.Fatalf("ParseErrors failed: %v", err)
	}
	if len(errs) != 2 || errs[0].HTTPStatus != 400 || errs[1].HTTPStatus != 404 {
		t.Fatalf("unexpected errors: %+v", errs)
	}

	routeBlk, _ := doc.FirstBlock("route")
	rt, err := ParseRoute("order.gwan", routeBlk)
	if err != nil {
		t.Fatalf("ParseRoute failed: %v", err)
	}
	if rt.Method != "POST" || rt.Path != "/api/v1/orders" || rt.Status != 201 {
		t.Fatalf("unexpected route: %+v", rt)
	}

	storeBlk, _ := doc.FirstBlock("store")
	st, err := ParseStore("order.gwan", storeBlk)
	if err != nil {
		t.Fatalf("ParseStore failed: %v", err)
	}
	if st.Port != "OrdersRepo" || st.Entity != "domain.Order" || st.Key != "ID" {
		t.Fatalf("unexpected store: %+v", st)
	}

	cBlk, _ := doc.FirstBlock("contract")
	c, err := ParseContract("order.gwan", cBlk)
	if err != nil {
		t.Fatalf("ParseContract failed: %v", err)
	}
	if len(c.Input) != 3 || len(c.Output) != 2 {
		t.Fatalf("unexpected contract counts: in=%d out=%d", len(c.Input), len(c.Output))
	}
	if c.Input[0].From != "header.x-user-id" || c.Input[0].Validate[0] != "required" {
		t.Fatalf("unexpected input[0]: %+v", c.Input[0])
	}
	if c.Input[2].JSONName != "custom_field" {
		t.Fatalf("expected custom_field json name, got %q", c.Input[2].JSONName)
	}
}

func TestParseRouteAuthRateLimitCronSubscribe(t *testing.T) {
	src := `
<route method="POST" path="/admin/jobs" auth="admin" rateLimit="60/m" />
<cron every="5m" />
<subscribe topic="order.created" />
`
	doc, err := sfc.Parse("job.gwan", src)
	if err != nil {
		t.Fatal(err)
	}
	rtBlk, _ := doc.FirstBlock("route")
	rt, err := ParseRoute("job.gwan", rtBlk)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Auth != "admin" || rt.RateLimit != "60/m" {
		t.Fatalf("unexpected route auth/rateLimit: %+v", rt)
	}

	cronBlk, _ := doc.FirstBlock("cron")
	cr, err := ParseCron("job.gwan", cronBlk)
	if err != nil || cr.Every != "5m" {
		t.Fatalf("unexpected cron: %+v err=%v", cr, err)
	}

	subBlk, _ := doc.FirstBlock("subscribe")
	sub, err := ParseSubscribe("job.gwan", subBlk)
	if err != nil || sub.Topic != "order.created" {
		t.Fatalf("unexpected subscribe: %+v err=%v", sub, err)
	}
}
