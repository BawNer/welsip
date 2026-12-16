package main

import (
	"log"
	"net/http"

	"github.com/BawNer/welsip/benchmarks/welsipapp"
)

func main() {
	log.Fatal(http.ListenAndServe(":8080", welsipapp.NewHandler()))
}
