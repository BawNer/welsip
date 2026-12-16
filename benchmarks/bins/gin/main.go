package main

import (
	"log"
	"net/http"

	"github.com/BawNer/welsip/benchmarks/frameworks/ginapp"
)

func main() {
	log.Fatal(http.ListenAndServe(":8080", ginapp.NewHandler()))
}
