package main

import (
	"log"
	"net/http"

	"github.com/BawNer/welsip/benchmarks/welsipv10app"
)

func main() {
	log.Fatal(http.ListenAndServe(":8080", welsipv10app.NewHandler()))
}
