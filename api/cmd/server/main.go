// Command server is the WCA round-announcement API: chi + pgx/Postgres, SSE
// live updates, and the WCA OAuth setup flow. The Next.js app (../web) is the
// only client and proxies to it.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"wcaannounce/internal/config"
	"wcaannounce/internal/httpx"
	"wcaannounce/internal/pg"
	"wcaannounce/internal/seed"
	"wcaannounce/internal/wca"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	ctx := context.Background()
	store, err := pg.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer store.Close()

	if err := store.Migrate(ctx); err != nil {
		log.Fatalf("migrate: %v", err)
	}

	// First-run seed: if no competition is loaded, take BOOTSTRAP_WCIF, else
	// the last-cached wcif recorded in meta, else start empty (wait for /setup).
	if meta, _ := store.Meta(ctx); meta["competition_id"] == "" {
		src := cfg.Bootstrap
		if src == "" {
			src = meta["wcif_path"]
		}
		if src != "" {
			if _, err := seed.ApplyFile(ctx, store, src); err != nil {
				log.Printf("bootstrap seed from %s failed: %v", src, err)
			} else {
				log.Printf("seeded from %s", src)
			}
		} else {
			log.Printf("no competition loaded -- start it from the web /setup page")
		}
	}
	if meta, _ := store.Meta(ctx); meta["schedule_errors"] != "" && meta["schedule_errors"] != "null" && meta["schedule_errors"] != "[]" {
		log.Printf("!! schedule errors present -- the console shows them as a pre-competition gate")
	}

	wcaClient := wca.New(cfg.WCAOrigin, cfg.WCAClientID, cfg.WCAClientSecret, cfg.WCAScope)
	srv := httpx.NewServer(cfg, store, wcaClient)

	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Router(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("api listening on %s (public %s, web %s, wca_login=%v)",
			cfg.Addr, cfg.PublicURL, cfg.WebURL, cfg.WCAConfigured())
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	log.Print("shutting down")
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutCtx)
}
