// Command server runs the web app.
package main

import (
	"log/slog"
	"net/http"
	"os"

	"github.com/cleonvoid/rent-rooms-management/internal/web"
)

func main() {
	addr := ":8080"
	slog.Info("listening", "addr", addr)
	if err := http.ListenAndServe(addr, web.New(web.Config{})); err != nil {
		slog.Error("server stopped", "err", err)
		os.Exit(1)
	}
}
