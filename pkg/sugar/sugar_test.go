package sugar

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func assertValidGoFuncBody(t *testing.T, code string) {
	t.Helper()
	wrapped := "package testpkg\n\nimport (\n\t\"context\"\n\t\"fmt\"\n\t\"gwan/runtime/gwanrt\"\n)\n\nvar _ = context.Background\nvar _ = fmt.Errorf\nvar _ = gwanrt.Coalesce[int]\n\n" + code
	fset := token.NewFileSet()
	if _, err := parser.ParseFile(fset, "out.go", wrapped, parser.AllErrors); err != nil {
		t.Fatalf("desugared Go failed to parse:\n%s\nerr: %v", code, err)
	}
}

func TestTransformInjectAndDecorators(t *testing.T) {
	src := `
  orders := inject[ports.OrdersRepo]()
  users  := inject[ports.UsersReader]()

  @tx
  @trace("orders.create")
  @retry(3)
  async func Execute(in Input) (Output, error) {
    return Output{}, nil
  }
`
	res, err := Transform(src, "create.gwan", 10)
	if err != nil {
		t.Fatalf("Transform failed: %v", err)
	}
	if len(res.Deps) != 2 || res.Deps[0].VarName != "orders" || res.Deps[1].Type != "ports.UsersReader" {
		t.Fatalf("unexpected deps: %+v", res.Deps)
	}
	if len(res.Decorators) != 3 || res.Decorators[0].Name != "tx" || res.Decorators[1].Arg != "orders.create" || res.Decorators[2].Arg != "3" {
		t.Fatalf("unexpected decorators: %+v", res.Decorators)
	}
	if !strings.Contains(res.Code, "func Execute(ctx context.Context, in Input) (Output, error)") {
		t.Fatalf("expected async func rewrite, got:\n%s", res.Code)
	}
	assertValidGoFuncBody(t, res.Code)
}

func TestTransformAsyncAwaitAndAll(t *testing.T) {
	src := `
  async func Execute(id string) (string, error) {
    fut := async loadName(ctx, id)
    name := await fut?
    a, b := await.all(
      loadOne(ctx, name),
      loadTwo(ctx, id),
    )?
    return a + b, nil
  }
`
	res, err := Transform(src, "get.gwan", 1)
	if err != nil {
		t.Fatalf("Transform failed: %v", err)
	}
	if !res.UsesRuntime || !res.UsesFmt {
		t.Fatalf("expected UsesRuntime and UsesFmt to be true")
	}
	if !strings.Contains(res.Code, "gwanrt.Async2(ctx, loadName, ctx, id)") {
		t.Fatalf("expected Async2 rewrite, got:\n%s", res.Code)
	}
	if !strings.Contains(res.Code, "gwanrt.NewGroup(ctx)") || !strings.Contains(res.Code, "_g0.Ctx()") {
		t.Fatalf("expected Group rewrite with ctx replacement, got:\n%s", res.Code)
	}
	assertValidGoFuncBody(t, res.Code)
}

func TestTransformArrowNullishTryOp(t *testing.T) {
	src := `
  func Process(items []Item, limit int) (int64, error) {
    lim := limit ?? 20
    _ = lim
    active := items.filter(i => i.Qty > 0)
    skus := active.map[string](i => i.SKU)
    _ = skus
    total := active.reduce(int64(0), (acc, i) => acc + i.Price*int64(i.Qty))
    add := (a int, b int64) int64 => int64(a) + b
    val := fetchVal(total)?
    saveVal(val)?
    return add(1, val), nil
  }
`
	res, err := Transform(src, "process.gwan", 20)
	if err != nil {
		t.Fatalf("Transform failed: %v", err)
	}
	if !strings.Contains(res.Code, "gwanrt.Coalesce(limit, 20)") {
		t.Fatalf("expected Coalesce rewrite, got:\n%s", res.Code)
	}
	if !strings.Contains(res.Code, "[:0:0]") {
		t.Fatalf("expected zero-alloc filter loop, got:\n%s", res.Code)
	}
	if !strings.Contains(res.Code, "make([]string, 0, len(") {
		t.Fatalf("expected typed map loop, got:\n%s", res.Code)
	}
	if !strings.Contains(res.Code, "func(a int, b int64) int64 { return int64(a) + b }") {
		t.Fatalf("expected typed arrow rewrite, got:\n%s", res.Code)
	}
	if !strings.Contains(res.Code, `fmt.Errorf("process.gwan:`) {
		t.Fatalf("expected try operator error wrapping, got:\n%s", res.Code)
	}
	assertValidGoFuncBody(t, res.Code)
}
