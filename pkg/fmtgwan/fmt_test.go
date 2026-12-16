package fmtgwan

import (
	"strings"
	"testing"
)

func TestFormatIdempotencyAndAlignment(t *testing.T) {
	input := `<route status="201" path="/api/v1/orders" method="POST" />
<store key="ID" entity="domain.Order" port="OrdersRepo" />
<errors>
ErrA = "short" @http(400)
ErrMuchLonger = "longer message" @http(404)
</errors>
<contract>
input {
UserID string @validate("required") @from("auth.sub")
Items []domain.OrderItem @validate("min=1")
}
output {
}
</contract>
<usecase>
      orders := inject[ports.OrdersRepo]()


      @tx
      async func Execute(in Input) (Output, error) {
        orders.Save(order)?
        return gwan.Map[Output](order), nil
      }
</usecase>
`

	once, err := Format("test.gwan", input)
	if err != nil {
		t.Fatalf("Format failed: %v", err)
	}

	if !strings.Contains(once, `<route method="POST" path="/api/v1/orders" status="201" />`) {
		t.Fatalf("expected canonical route attribute order:\n%s", once)
	}
	if !strings.Contains(once, `<store port="OrdersRepo" entity="domain.Order" key="ID" />`) {
		t.Fatalf("expected canonical store attribute order:\n%s", once)
	}
	if !strings.Contains(once, "  output {}") {
		t.Fatalf("expected compact empty output {}:\n%s", once)
	}
	if !strings.Contains(once, "  orders := inject[ports.OrdersRepo]()") {
		t.Fatalf("expected normalized 2-space indent in <usecase>:\n%s", once)
	}
	if !strings.Contains(once, "orders.Save(order)?") {
		t.Fatalf("Go+ sugar corrupted:\n%s", once)
	}

	twice, err := Format("test.gwan", once)
	if err != nil {
		t.Fatalf("second Format failed: %v", err)
	}
	if once != twice {
		t.Fatalf("Format is not idempotent:\n--- once ---\n%s\n--- twice ---\n%s", once, twice)
	}
}
