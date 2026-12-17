package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BawNer/welsip/pkg/compiler"
)

func TestRunInitSetsVersionAndPureGo(t *testing.T) {
	tmp := t.TempDir()
	if err := runInit([]string{"demo", "--dir", tmp, "--yes"}); err != nil {
		t.Fatalf("runInit failed: %v", err)
	}
	projDir := filepath.Join(tmp, "demo")

	goModBytes, err := os.ReadFile(filepath.Join(projDir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	goMod := string(goModBytes)
	wantReq := "require github.com/BawNer/welsip v" + version
	if !strings.Contains(goMod, wantReq) || strings.Contains(goMod, "v0.0.0") {
		t.Fatalf("go.mod = %q, want %q and no v0.0.0", goMod, wantReq)
	}

	cfgBytes, err := os.ReadFile(filepath.Join(projDir, "welsip.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfgBytes), `"edition": "pure-go"`) {
		t.Fatalf("welsip.json missing pure-go edition:\n%s", string(cfgBytes))
	}

	if _, err := compiler.Compile(projDir); err != nil {
		t.Fatalf("compiler.Compile on initialized pure-go project failed: %v", err)
	}
}
