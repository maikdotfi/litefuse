// Command litefuse is a lightweight, single-binary LLM observability server:
// OTLP/HTTP in, SQLite store, server-rendered HTML out.
package main

import (
	"context"
	"embed"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"litefuse/internal/db"
	"litefuse/internal/demo"
	"litefuse/internal/handlers"
	"litefuse/internal/ingest"
	"litefuse/internal/models"
)

//go:embed all:web/templates
var templatesFS embed.FS

//go:embed all:web/static
var staticFS embed.FS

func main() {
	cfg := loadConfig()

	database, err := db.Open(cfg.dbPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer database.Close()
	store := models.New(database)

	pricing, err := ingest.LoadPricing(cfg.pricingPath)
	if err != nil {
		log.Fatalf("load pricing %q: %v", cfg.pricingPath, err)
	}

	tmplSub, err := fs.Sub(templatesFS, "web/templates")
	if err != nil {
		log.Fatalf("templates fs: %v", err)
	}
	h, err := handlers.New(store, tmplSub)
	if err != nil {
		log.Fatalf("parse templates: %v", err)
	}

	staticSub, err := fs.Sub(staticFS, "web/static")
	if err != nil {
		log.Fatalf("static fs: %v", err)
	}

	mux := http.NewServeMux()
	h.Routes(mux)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(staticSub))))
	ingestor := ingest.NewIngestor(store, pricing)
	mux.HandleFunc("POST /v1/traces", ingestor.Handle)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if cfg.demo {
		n, err := demo.Seed(ctx, store, 60, 10)
		if err != nil {
			log.Fatalf("demo seed: %v", err)
		}
		log.Printf("demo: seeded %d sample traces over the last 10 days", n)
	}

	if cfg.retentionDays > 0 {
		go runRetention(ctx, store, cfg.retentionDays)
	}

	srv := &http.Server{Addr: cfg.addr, Handler: logRequests(mux)}
	go func() {
		log.Printf("litefuse listening on %s (db=%s, retention=%dd)", cfg.addr, cfg.dbPath, cfg.retentionDays)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("serve: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down…")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(shutdownCtx)
}

type config struct {
	dbPath        string
	addr          string
	pricingPath   string
	retentionDays int
	demo          bool
}

// loadConfig reads flags, falling back to LITEFUSE_* env vars.
func loadConfig() config {
	var c config
	flag.StringVar(&c.dbPath, "db", env("LITEFUSE_DB", "litefuse.db"), "SQLite database path")
	flag.StringVar(&c.addr, "addr", env("LITEFUSE_ADDR", ":4000"), "HTTP listen address")
	flag.StringVar(&c.pricingPath, "pricing", env("LITEFUSE_PRICING", ""), "optional pricing.json path")
	flag.IntVar(&c.retentionDays, "retention-days", envInt("LITEFUSE_RETENTION_DAYS", 0), "prune traces older than N days (0 = keep forever)")
	flag.BoolVar(&c.demo, "demo", false, "seed the database with synthetic sample traces on startup, then serve")
	flag.Parse()
	return c
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// runRetention prunes old traces on startup and every 6 hours thereafter.
func runRetention(ctx context.Context, store *models.Store, days int) {
	prune := func() {
		cutoff := time.Now().AddDate(0, 0, -days).UnixNano()
		n, err := store.PruneOlderThan(ctx, cutoff)
		if err != nil {
			log.Printf("retention: %v", err)
			return
		}
		if n > 0 {
			log.Printf("retention: pruned %d traces older than %d days", n, days)
		}
	}
	prune()
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			prune()
		}
	}
}

// logRequests is a tiny access log middleware.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Printf("%s %s %s", r.Method, r.URL.Path, time.Since(start).Round(time.Millisecond))
	})
}
