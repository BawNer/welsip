package main

import (
	"log"
	"net/http"

	"github.com/BawNer/welsip/benchmarks/frameworks/kratosapp"
)

func main() {
	log.Fatal(http.ListenAndServe(":8080", kratosapp.NewHandler()))
}
