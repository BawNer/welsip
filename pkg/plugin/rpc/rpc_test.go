package rpc

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/BawNer/welsip/pkg/ir"
	"github.com/BawNer/welsip/pkg/plugin"
)

func TestRPCPluginGeneratesProtoAndValidGo(t *testing.T) {
	proj := &ir.Project{
		ModulePath: "orders",
		OutDir:     "internal/gen",
		Domain: []ir.DomainFile{{
			Entities: []ir.Entity{{
				Name: "Order",
				Fields: []ir.Field{
					{Name: "ID", Type: "string", JSONName: "id"},
					{Name: "Total", Type: "int64", JSONName: "total"},
				},
			}},
		}},
		Features: []ir.Feature{{
			Name:    "OrdersCreate",
			RelPath: "features/orders/create.wsp",
			RPC:     &ir.RPCDef{Service: "OrdersService", Method: "CreateOrder", Line: 2},
			Contract: &ir.Contract{
				Input:  []ir.Field{{Name: "UserID", Type: "string", JSONName: "user_id"}},
				Output: []ir.Field{{Name: "OrderID", Type: "string", JSONName: "order_id"}},
			},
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
	if len(out.Files) != 2 {
		t.Fatalf("expected 2 files (.proto + handlers.go), got %d", len(out.Files))
	}
	if len(out.ServerMounts) != 1 || out.ServerMounts[0].FeatureSelector != "rpc" || out.ServerMounts[0].RoutePrefix != "/rpc/" {
		t.Fatalf("unexpected ServerMounts: %+v", out.ServerMounts)
	}

	proto := out.Files[0].Content
	if !strings.Contains(proto, `syntax = "proto3";`) ||
		!strings.Contains(proto, `service OrdersService`) ||
		!strings.Contains(proto, `rpc CreateOrder(OrdersCreateInput) returns (OrdersCreateOutput);`) {
		t.Fatalf("unexpected proto output:\n%s", proto)
	}

	fset := token.NewFileSet()
	if _, err := parser.ParseFile(fset, out.Files[1].RelPath, out.Files[1].Content, parser.AllErrors); err != nil {
		t.Fatalf("generated rpc handler failed to parse: %v\n%s", err, out.Files[1].Content)
	}
}
