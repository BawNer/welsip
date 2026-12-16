package main

import (
	"log"
	"net/http"

	"github.com/BawNer/welsip/benchmarks/frameworks/nethttp"
)

func main() {
	log.Fatal(http.ListenAndServe(":8080", nethttp.NewHandler()))
}
