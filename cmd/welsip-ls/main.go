package main

import (
	"fmt"
	"os"

	"github.com/BawNer/welsip/pkg/lsp"
)

func main() {
	if err := lsp.NewServer(os.Stdin, os.Stdout).Serve(); err != nil {
		fmt.Fprintf(os.Stderr, "welsip-ls error: %v\n", err)
		os.Exit(1)
	}
}
