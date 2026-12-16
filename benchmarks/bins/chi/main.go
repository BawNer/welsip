package main

import (
	"log"
	"net/http"

	"github.com/BawNer/welsip/benchmarks/frameworks/chiapp"
)

func main() {
	log.Fatal(http.ListenAndServe(":8080", chiapp.NewHandler()))
}
