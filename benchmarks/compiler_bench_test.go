package benchmarks

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	compilerv10 "github.com/BawNer/gwan/pkg/compiler"
	compilerv17 "github.com/BawNer/welsip/pkg/compiler"
)

func generateSyntheticProject(tb testing.TB, numFeatures int) string {
	tb.Helper()
	dir := tb.TempDir()

	writeFile := func(rel, content string) {
		tb.Helper()
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			tb.Fatal(err)
		}
	}

	writeFile("welsip.json", `{
  "module": "synth",
  "addr": ":8080",
  "edition": "2026",
  "plugins": ["httpstd"]
}
`)

	writeFile("domain/item.wsp", `<entity name="LineItem">
  SKU   string
  Qty   int
  Price int64
</entity>

<entity name="Record">
  ID     string
  Name   string
  Total  int64
  Status string
</entity>

<errors>
  ErrRecordNotFound = "record not found" @http(404)
</errors>
`)

	for i := range numFeatures {
		if i%2 == 0 {
			content := fmt.Sprintf(`<route method="POST" path="/api/v1/res%d" status="201" />

<contract>
  input {
    UserID string            @validate("required,min=3,max=64")
    Email  string            @validate("required,email")
    Items  []domain.LineItem @validate("min=1")
  }

  output {
    ID    string
    Total int64
  }
</contract>

<usecase>
  async func Execute(in Input) (Output, error) {
    active := in.Items.filter(it => it.Qty > 0)
    total := active.reduce(int64(0), (acc, it) => acc + it.Price*int64(it.Qty))
    return Output{ID: "id-1", Total: total}, nil
  }
</usecase>
`, i)
			writeFile(fmt.Sprintf("features/mod%03d/create.wsp", i), content)
		} else {
			content := fmt.Sprintf(`<route method="GET" path="/api/v1/res%d/{id}" status="200" />

<contract>
  input {
    ID string @from("path.id") @validate("required")
  }

  output {
    Record *domain.Record
  }
</contract>

<usecase>
  async func Execute(in Input) (Output, error) {
    if in.ID == "missing" {
      return Output{}, domain.ErrRecordNotFound
    }
    return Output{
      Record: &domain.Record{
        ID:     in.ID,
        Name:   "sample",
        Total:  100,
        Status: "ok",
      },
    }, nil
  }
</usecase>
`, i)
			writeFile(fmt.Sprintf("features/mod%03d/get.wsp", i), content)
		}
	}

	return dir
}

func generateSyntheticProjectV10(tb testing.TB, numFeatures int) string {
	tb.Helper()
	dir := tb.TempDir()

	writeFile := func(rel, content string) {
		tb.Helper()
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			tb.Fatal(err)
		}
	}

	writeFile("gwan.json", `{
  "module": "synth",
  "addr": ":8080",
  "plugins": ["httpstd"]
}
`)

	writeFile("domain/item.gwan", `<entity name="LineItem">
  SKU   string
  Qty   int
  Price int64
</entity>

<entity name="Record">
  ID     string
  Name   string
  Total  int64
  Status string
</entity>

<errors>
  ErrRecordNotFound = "record not found" @http(404)
</errors>
`)

	for i := range numFeatures {
		if i%2 == 0 {
			content := fmt.Sprintf(`<route method="POST" path="/api/v1/res%d" status="201" />

<contract>
  input {
    UserID string            @validate("required,min=3,max=64")
    Email  string            @validate("required")
    Items  []domain.LineItem @validate("min=1")
  }

  output {
    ID    string
    Total int64
  }
</contract>

<usecase>
  async func Execute(in Input) (Output, error) {
    active := in.Items.filter(it => it.Qty > 0)
    total := active.reduce(int64(0), (acc, it) => acc + it.Price*int64(it.Qty))
    return Output{ID: "id-1", Total: total}, nil
  }
</usecase>
`, i)
			writeFile(fmt.Sprintf("features/mod%03d/create.gwan", i), content)
		} else {
			content := fmt.Sprintf(`<route method="GET" path="/api/v1/res%d/{id}" status="200" />

<contract>
  input {
    ID string @from("path.id") @validate("required")
  }

  output {
    Record *domain.Record
  }
</contract>

<usecase>
  async func Execute(in Input) (Output, error) {
    if in.ID == "missing" {
      return Output{}, domain.ErrRecordNotFound
    }
    return Output{
      Record: &domain.Record{
        ID:     in.ID,
        Name:   "sample",
        Total:  100,
        Status: "ok",
      },
    }, nil
  }
</usecase>
`, i)
			writeFile(fmt.Sprintf("features/mod%03d/get.gwan", i), content)
		}
	}

	return dir
}

func BenchmarkCompiler_FullBuild(b *testing.B) {
	for _, ver := range []struct {
		name    string
		gen     func(testing.TB, int) string
		compile func(string) error
	}{
		{
			name: "v1_0_0",
			gen:  generateSyntheticProjectV10,
			compile: func(dir string) error {
				_, err := compilerv10.Compile(dir)
				return err
			},
		},
		{
			name: "v1_11_1",
			gen:  generateSyntheticProject,
			compile: func(dir string) error {
				_, err := compilerv17.Compile(dir)
				return err
			},
		},
	} {
		for _, n := range []int{10, 50, 100} {
			b.Run(fmt.Sprintf("%s/%d_features", ver.name, n), func(b *testing.B) {
				dir := ver.gen(b, n)
				genDir := filepath.Join(dir, "internal", "gen")
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					b.StopTimer()
					if err := os.RemoveAll(genDir); err != nil {
						b.Fatal(err)
					}
					b.StartTimer()
					if err := ver.compile(dir); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

func BenchmarkCompiler_IncrementalNoop(b *testing.B) {
	for _, ver := range []struct {
		name    string
		gen     func(testing.TB, int) string
		compile func(string) (int, error)
	}{
		{
			name: "v1_0_0",
			gen:  generateSyntheticProjectV10,
			compile: func(dir string) (int, error) {
				res, err := compilerv10.Compile(dir)
				if err != nil {
					return 0, err
				}
				return res.Stats.Written, nil
			},
		},
		{
			name: "v1_11_1",
			gen:  generateSyntheticProject,
			compile: func(dir string) (int, error) {
				res, err := compilerv17.Compile(dir)
				if err != nil {
					return 0, err
				}
				return res.Stats.Written, nil
			},
		},
	} {
		for _, n := range []int{10, 50, 100} {
			b.Run(fmt.Sprintf("%s/%d_features", ver.name, n), func(b *testing.B) {
				dir := ver.gen(b, n)
				if _, err := ver.compile(dir); err != nil {
					b.Fatal(err)
				}
				b.ReportAllocs()
				b.ResetTimer()
				for b.Loop() {
					written, err := ver.compile(dir)
					if err != nil {
						b.Fatal(err)
					}
					if written != 0 {
						b.Fatalf("expected 0 written files on noop build, got %d", written)
					}
				}
			})
		}
	}
}
