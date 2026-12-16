package sqlstore

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/BawNer/welsip/pkg/ir"
	"github.com/BawNer/welsip/pkg/plugin"
	"github.com/BawNer/welsip/pkg/sfc"
)

func TestSQLStoreGeneratesValidGo(t *testing.T) {
	src := `
<sql port="OrdersSQLRepo">
  -- name: Save(o *domain.Order) error
  INSERT INTO orders (id, user_id, total, status, created_at) VALUES ($1, $2, $3, $4, $5);

  -- name: GetByID(id string) (*domain.Order, error)
  SELECT id, user_id, total, status, created_at FROM orders WHERE id = $1;

  -- name: List() ([]*domain.Order, error)
  SELECT id, user_id, total, status, created_at FROM orders;
</sql>
`
	doc, err := sfc.Parse("orders.wsp", src)
	if err != nil {
		t.Fatal(err)
	}

	proj := &ir.Project{
		ModulePath: "orders",
		OutDir:     "internal/gen",
		Domain: []ir.DomainFile{{
			Entities: []ir.Entity{{
				Name: "Order",
				Fields: []ir.Field{
					{Name: "ID", Type: "string"},
					{Name: "UserID", Type: "string"},
					{Name: "Items", Type: "[]OrderItem"},
					{Name: "Total", Type: "int64"},
					{Name: "Status", Type: "string"},
					{Name: "CreatedAt", Type: "time.Time"},
				},
			}},
		}},
		Features: []ir.Feature{{
			Name:        "OrdersCreate",
			RelPath:     "features/orders/create.wsp",
			ExtraBlocks: doc.Blocks,
		}},
	}

	out, err := New().Generate(&plugin.Context{
		Project:    proj,
		ModulePath: "orders",
		OutDir:     "internal/gen",
	})
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	if len(out.Files) != 3 {
		t.Fatalf("expected 3 files (tx.go, port, adapter), got %d", len(out.Files))
	}
	if len(out.DIProviders) != 2 ||
		out.DIProviders[0].PortType != "ports.OrdersSQLRepo" ||
		out.DIProviders[1].PortType != "welsiprt.TxManager" {
		t.Fatalf("unexpected DIProviders: %+v", out.DIProviders)
	}

	fset := token.NewFileSet()
	for _, f := range out.Files {
		if _, err := parser.ParseFile(fset, f.RelPath, f.Content, parser.AllErrors); err != nil {
			t.Fatalf("generated file %s failed to parse: %v\n%s", f.RelPath, err, f.Content)
		}
	}

	adapter := out.Files[2].Content
	if !strings.Contains(adapter, "conn := ConnFromCtx(ctx, s.db)") ||
		!strings.Contains(adapter, "conn.ExecContext") ||
		!strings.Contains(adapter, "o.ID, o.UserID, o.Total, o.Status, o.CreatedAt") ||
		!strings.Contains(adapter, "sql.ErrNoRows") {
		t.Fatalf("unexpected adapter code:\n%s", adapter)
	}
	txHelper := out.Files[0].Content
	if !strings.Contains(txHelper, "SAVEPOINT ") || !strings.Contains(txHelper, "WithinTxOptions") {
		t.Fatalf("expected SAVEPOINT + WithinTxOptions in tx helper:\n%s", txHelper)
	}
}
