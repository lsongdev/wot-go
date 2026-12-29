// Package web serves the embedded management panel and its same-origin API.
package web

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed ui
var assets embed.FS

func Handler(api http.Handler) http.Handler {
	ui, err := fs.Sub(assets, "ui")
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/things", api)
	mux.Handle("/things/", api)
	mux.Handle("/api/", api)
	mux.Handle("/", http.FileServer(http.FS(ui)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' https://lsong.org/scripts/; style-src 'self' https://lsong.org/stylesheets/; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}
