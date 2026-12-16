package lsp

import (
	"strings"
	"testing"
)

func TestProjectToGoAndDiagnosticsMapping(t *testing.T) {
	src := `<entity name="Order">
  ID    string
  Total int64
</entity>

<contract>
  input {
    ID string
  }
  output {
    Total int64
  }
</contract>

<usecase>
  async func Execute(in Input) (Output, error) {
    val := 1 +
    return Output{Total: val}, nil
  }
</usecase>
`
	vdoc, err := ProjectToGo("file:///tmp/order.wsp", src)
	if err != nil {
		t.Fatalf("ProjectToGo failed: %v", err)
	}
	if !strings.Contains(vdoc.GoCode, "type Order struct") ||
		!strings.Contains(vdoc.GoCode, "func Execute(ctx context.Context, in Input)") {
		t.Fatalf("unexpected projected Go code:\n%s", vdoc.GoCode)
	}
	if len(vdoc.Diagnostics) == 0 {
		t.Fatalf("expected Go syntax diagnostic on incomplete expression `1 +`")
	}

	// `val := 1 +` is at 1-based line 17 (0-based line 16) or nearby `return` on line 18 (0-based 17).
	d := vdoc.Diagnostics[0]
	if d.Source != "welsip-go" || d.Range.Start.Line < 15 || d.Range.Start.Line > 18 {
		t.Fatalf("expected mapped diagnostic around .wsp line 17-18, got %+v", d)
	}

	// Also verify AnalyzeDocument surfaces it
	diags := AnalyzeDocument("file:///tmp/order.wsp", src)
	foundGoErr := false
	for _, dg := range diags {
		if dg.Source == "welsip-go" {
			foundGoErr = true
		}
	}
	if !foundGoErr {
		t.Fatalf("expected AnalyzeDocument to include welsip-go diagnostic, got %+v", diags)
	}
}
