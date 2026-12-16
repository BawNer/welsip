package main

import (
	"fmt"
	"os"

	"github.com/BawNer/gwan/pkg/lsp"
)

func main() {
	if err := lsp.NewServer(os.Stdin, os.Stdout).Serve(); err != nil {
		fmt.Fprintf(os.Stderr, "gwan-ls error: %v\n", err)
		os.Exit(1)
	}
}
