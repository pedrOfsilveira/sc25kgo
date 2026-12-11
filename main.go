// Command sc25k is a self-hosted Couch to 5K web app: one binary that serves
// the UI and a small JSON API backed by a SQLite file.
//
// Configuration (flags override environment variables):
//
//	-addr / SC25K_ADDR       listen address           (default ":8080"; PORT is honoured too)
//	-db   / SC25K_DB         SQLite database file     (default "data/sc25k.db")
//	SC25K_PASSWORD           outer HTTP Basic Auth    (any username, this password)
//	SC25K_CLIENT_IP_HEADER   trusted proxy header with the client IP (login rate limit)
//	SC25K_SETUP_CODE         fixed first-run setup code (default: random, kept in the DB)
//	SC25K_PHOTOS_DIR         run photo directory      (default "<db dir>/photos")
//	SC25K_DEV_STATIC         serve UI from this dir   (development only)
//	SC25K_LOG_FORMAT         "text" (default) or "json"
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/pedrOfsilveira/sc25kgo/internal/server"
	"github.com/pedrOfsilveira/sc25kgo/internal/store"
	"github.com/pedrOfsilveira/sc25kgo/web"
)

// version is set at build time: go build -ldflags "-X main.version=v1.0.0"
var version = "dev"

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	addr := flag.String("addr", defaultAddr(), "listen address")
	dbPath := flag.String("db", env("SC25K_DB", "data/sc25k.db"), "SQLite database file")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return nil
	}

	logger := newLogger()
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	var static fs.FS = web.Static()
	if dir := os.Getenv("SC25K_DEV_STATIC"); dir != "" {
		static = os.DirFS(dir)
		logger.Warn("serving UI from disk (development mode)", "dir", dir)
	}

	password := os.Getenv("SC25K_PASSWORD")
	photoDir := env("SC25K_PHOTOS_DIR", filepath.Join(filepath.Dir(*dbPath), "photos"))
	handler := server.New(st, server.Options{
		Password: password,
		Static:   static,
		PhotoDir: photoDir,
		Logger:   logger,

		ClientIPHeader: os.Getenv("SC25K_CLIENT_IP_HEADER"),
		SetupCode:      os.Getenv("SC25K_SETUP_CODE"),
	})
	srv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       60 * time.Second, // photo uploads over mobile data
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errc := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", *addr, "db", *dbPath, "photos", photoDir,
			"version", version, "auth", password != "")
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		logger.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown: %w", err)
		}
	}
	return nil
}

// defaultAddr prefers SC25K_ADDR, then PORT (set by Fly.io and most PaaS).
func defaultAddr() string {
	if v := os.Getenv("SC25K_ADDR"); v != "" {
		return v
	}
	if p := os.Getenv("PORT"); p != "" {
		return ":" + p
	}
	return ":8080"
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func newLogger() *slog.Logger {
	if os.Getenv("SC25K_LOG_FORMAT") == "json" {
		return slog.New(slog.NewJSONHandler(os.Stdout, nil))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, nil))
}
