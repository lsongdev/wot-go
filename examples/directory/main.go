// Run an in-memory directory on loopback for local development.
package main

import (
	"log"
	"net/http"
	"time"

	"github.com/lsongdev/wot-go/directory"
)

func main() {
	d := &directory.Server{}
	server := &http.Server{
		Addr:              "127.0.0.1:8081",
		Handler:           d.Handler(nil),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
	log.Println("Directory: http://127.0.0.1:8081/things")
	log.Fatal(server.ListenAndServe())
}
