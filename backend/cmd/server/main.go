// Command server is the WCA round-announcement API: chi + pgx/Postgres, SSE
// live updates, and the WCA OAuth setup flow. The Next.js app (../web) is the
// only client and proxies to it.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	// Embed the zoneinfo DB so time.LoadLocation("Europe/Zurich") works even
	// on a minimal container (no system tzdata) -- otherwise every local time
	// in the report and displays silently falls back to UTC.
	_ "time/tzdata"

	"wcaannounce/internal/config"
	"wcaannounce/internal/httpx"
	"wcaannounce/internal/pg"
	"wcaannounce/internal/seed"
	"wcaannounce/internal/wca"
)

func newLogger(level, format string) *slog.Logger {
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(level)); err != nil {
		lvl = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: lvl}
	var h slog.Handler = slog.NewTextHandler(os.Stdout, opts)
	if strings.EqualFold(format, "json") {
		h = slog.NewJSONHandler(os.Stdout, opts)
	}
	return slog.New(h)
}

func fatal(msg string, args ...any) {
	slog.Error(msg, args...)
	os.Exit(1)
}

func main() {
	slog.SetDefault(newLogger(os.Getenv("LOG_LEVEL"), os.Getenv("LOG_FORMAT")))

	cfg, err := config.Load()
	if err != nil {
		fatal("config", "err", err)
	}
	slog.SetDefault(newLogger(cfg.LogLevel, cfg.LogFormat)) // re-apply with defaults resolved

	ctx := context.Background()
	store, err := pg.New(ctx, cfg.DatabaseURL)
	if err != nil {
		fatal("connecting to database", "err", err)
	}
	defer store.Close()

	if err := store.Migrate(ctx); err != nil {
		fatal("running migrations", "err", err)
	}

	// First-run seed: a genuinely empty DB (nothing ever loaded) takes
	// BOOTSTRAP_WCIF if set, else starts empty and waits for the web /
	// picker. Postgres already persists across restarts, so this only ever
	// fires once, unlike the old single-tenant "reseed on every boot".
	comps, _ := store.ListCompetitions(ctx)
	if len(comps) == 0 {
		if cfg.Bootstrap == "" {
			slog.Info("no competition loaded -- choose one from the web app")
		} else if _, err := seed.ApplyFile(ctx, store, cfg.Bootstrap); err != nil {
			slog.Warn("bootstrap seed failed", "src", cfg.Bootstrap, "err", err)
		} else {
			slog.Info("seeded competition", "src", cfg.Bootstrap)
			comps, _ = store.ListCompetitions(ctx)
		}
	}
	for _, c := range comps {
		comp, _ := store.GetCompetition(ctx, c.ID)
		if comp == nil {
			continue
		}
		if comp.ScheduleErrorsRaw != "" && comp.ScheduleErrorsRaw != "null" && comp.ScheduleErrorsRaw != "[]" {
			slog.Warn("schedule errors present -- shown on /admin as a pre-competition gate", "competition", c.ID, "detail", comp.ScheduleErrorsRaw)
		}
		if cfg.WCAConfigured() {
			if ids := comp.AuthorizedIDsRaw; ids == "" || ids == "[]" || ids == "null" {
				slog.Warn("competition lists no delegates -- any signed-in WCA user can operate it; set ALLOWED_WCA_IDS to restrict", "competition", c.ID)
			}
		}
	}
	if cfg.SessionSecretEphemeral && cfg.WCAConfigured() {
		slog.Warn("SESSION_SECRET not set -- generated a random one; logins won't survive a restart")
	}

	wcaClient := wca.New(cfg.WCAOrigin, cfg.WCAClientID, cfg.WCAClientSecret, cfg.WCAScope)
	srv := httpx.NewServer(cfg, store, wcaClient)

	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Router(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		slog.Info("listening",
			"addr", cfg.Addr, "public_url", cfg.PublicURL, "web_url", cfg.WebURL,
			"wca_login", cfg.WCAConfigured())
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fatal("http server", "err", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	slog.Info("shutting down")
	srv.Shutdown() // close SSE streams so Shutdown doesn't block on them
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutCtx)
}
