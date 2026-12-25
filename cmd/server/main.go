// Command server runs the web app as the app database role.
//
//	APP_DATABASE_URL=postgres://app:…@localhost:5432/rentrooms LOGIN_KEY=… ID_KEY=… [TRUSTED_PROXY=127.0.0.1] [PUBLIC_URL=https://…] [ADDR=:8080] go run ./cmd/server
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	neturl "net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cleonvoid/rent-rooms-management/internal/rental"
	"github.com/cleonvoid/rent-rooms-management/internal/web"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	key := os.Getenv("LOGIN_KEY") // shared with the owner command, which clears waits with it
	if len(key) < 32 {
		return errors.New("LOGIN_KEY must be set, at least 32 bytes")
	}
	idKey, err := rental.ParseKey(os.Getenv("ID_KEY")) // seals tenants' ID numbers; lost key = lost ID numbers (SPEC-04 §5)
	if err != nil {
		return err
	}
	proxy := os.Getenv("TRUSTED_PROXY") // a typo would otherwise throttle every user as the proxy's one address
	if _, err := netip.ParseAddr(proxy); proxy != "" && err != nil {
		return fmt.Errorf("TRUSTED_PROXY is not an IP address: %w", err)
	}
	public := os.Getenv("PUBLIC_URL") // bill links point here, never at the request's Host (SPEC-09)
	if u, err := neturl.Parse(public); public != "" && (err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(public, "?") || strings.HasSuffix(public, "#")) {
		return errors.New("PUBLIC_URL must be an absolute http or https URL, or empty to turn sharing off")
	}
	url := os.Getenv("APP_DATABASE_URL")
	if url == "" {
		return errors.New("APP_DATABASE_URL is not set")
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return errors.New("APP_DATABASE_URL is not a valid connection string") // the parse error may echo the password
	}
	if !strings.Contains(url, "pool_max_conns") {
		cfg.MaxConns = 16 // a sign-in holds a connection while it hashes; the default (CPUs, at least 4) could starve pages
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	srv := &http.Server{
		Addr: cmp.Or(os.Getenv("ADDR"), ":8080"),
		Handler: web.New(web.Config{
			DB:           pool,
			LoginKey:     []byte(key),
			IDKey:        idKey,
			TrustedProxy: proxy,
			PublicURL:    strings.TrimRight(public, "/"),
		}),
		ReadHeaderTimeout: 10 * time.Second, // slow or stuck phone connections don't hold the server
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return err
	}
	slog.Info("listening", "addr", srv.Addr)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serve(ctx, srv, ln)
}

// serve runs srv until ctx ends, then takes no new requests and gives those in progress 8 seconds: docker stop kills after 10.
func serve(ctx context.Context, srv *http.Server, ln net.Listener) error {
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return srv.Shutdown(ctx)
}
