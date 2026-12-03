// Command server runs the access service of the contract-first example.
package main

import (
	"flag"
	"log"
	"net/http"

	"github.com/doejon/jonson"

	"github.com/doejon/jonson/internal/contract-first-example/internal/app"
	"github.com/doejon/jonson/internal/contract-first-example/internal/store"
)

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	flag.Parse()
	log.Printf("listening on %s, call it with the header X-Account: %s", *addr, store.AdminUuid)
	log.Fatal(http.ListenAndServe(*addr, app.New(store.New(), jonson.NewDebugSecret())))
}
