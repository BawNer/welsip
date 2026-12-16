package sfc

import (
	"strings"
	"testing"
)

func TestParseMultipleBlocksAndLineNumbers(t *testing.T) {
	src := `// top comment
<!-- html comment -->
<route method="POST" path="/api/v1/orders" status="201" />

<contract>
  input {
    UserID string @validate("required")
  }
</contract>

<usecase>
  orders := inject[ports.OrdersRepo]()
  // a < b check and string "</usecase>" should not close block
  s := "</usecase>"
  if 1 < 2 {
    _ = s
  }
</usecase>
`
	doc, err := Parse("create.gwan", src)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if len(doc.Blocks) != 3 {
		t.Fatalf("expected 3 blocks, got %d", len(doc.Blocks))
	}

	route := doc.Blocks[0]
	if route.Type != "route" || !route.SelfClosing || route.TagLine != 3 {
		t.Fatalf("unexpected route block: %+v", route)
	}
	if route.Attrs["method"] != "POST" || route.Attrs["path"] != "/api/v1/orders" || route.Attrs["status"] != "201" {
		t.Fatalf("unexpected route attrs: %+v", route.Attrs)
	}

	contract := doc.Blocks[1]
	if contract.Type != "contract" || contract.TagLine != 5 || contract.StartLine != 6 {
		t.Fatalf("unexpected contract lines: tag=%d start=%d", contract.TagLine, contract.StartLine)
	}

	uc := doc.Blocks[2]
	if uc.Type != "usecase" || uc.TagLine != 11 || uc.StartLine != 12 {
		t.Fatalf("unexpected usecase lines: tag=%d start=%d", uc.TagLine, uc.StartLine)
	}
	if !strings.Contains(uc.Content, `s := "</usecase>"`) {
		t.Fatalf("usecase content truncated prematurely: %q", uc.Content)
	}
}

func TestParseErrors(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "unclosed block",
			src:  "<usecase>\n  x := 1\n",
			want: "unclosed <usecase>",
		},
		{
			name: "mismatched close tag",
			src:  "<usecase>\n  x := 1\n</contract>\n",
			want: "mismatched closing tag </contract>",
		},
		{
			name: "unexpected content",
			src:  "hello\n<usecase></usecase>",
			want: "unexpected content outside SFC block",
		},
		{
			name: "unclosed comment",
			src:  "<!-- oops",
			want: "unclosed HTML comment",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse("bad.gwan", tc.src)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}
}
