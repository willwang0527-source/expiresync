package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/expiresync/internal/config"
	"github.com/expiresync/internal/engine"
	"github.com/expiresync/internal/logger"
	"github.com/expiresync/internal/scheduler"
	"github.com/expiresync/internal/state"
	"github.com/expiresync/internal/storage"
	"github.com/expiresync/internal/web"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "expiresync: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	// ── CLI flags ──────────────────────────────────────────────────────────────
	cfgPath := flag.String("config", "config.yaml", "path to YAML configuration file")
	runOnce := flag.Bool("run-once", false, "run one backup cycle immediately and exit")
	dryRun := flag.Bool("dry-run", false, "scan and list files that would be backed up, without uploading or deleting")
	webAddr := flag.String("web", "", "start web UI on this address (e.g. :8080)")
	flag.Parse()

	// ── Configuration ──────────────────────────────────────────────────────────
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	// ── Logger ─────────────────────────────────────────────────────────────────
	if err := logger.Init(cfg.Logging); err != nil {
		return fmt.Errorf("init logger: %w", err)
	}

	// If web mode is requested, attach the SSE log hub NOW (before creating
	// engine/scheduler) so all components share the same logger that writes
	// to both the configured output AND the web SSE stream.
	var logHub *web.LogHub
	if *webAddr != "" {
		logHub = web.NewLogHub()
		logger.AddWriter(logHub)
	}

	log := logger.Get()
	log.Info("expiresync starting",
		slog.String("config", *cfgPath),
		slog.String("storage_type", cfg.Storage.Type),
	)

	// ── State DB ───────────────────────────────────────────────────────────────
	stateDB, err := state.Open(cfg.Scan.StateDB)
	if err != nil {
		return fmt.Errorf("open state db: %w", err)
	}
	defer func() {
		if err := stateDB.Close(); err != nil {
			log.Warn("state db close error", slog.String("error", err.Error()))
		}
	}()

	// ── Object Storage backend ─────────────────────────────────────────────────
	store, err := storage.New(cfg.Storage, log)
	if err != nil {
		return fmt.Errorf("create storage backend: %w", err)
	}
	defer store.Close()

	// ── Engine ─────────────────────────────────────────────────────────────────
	eng := engine.New(cfg, store, stateDB, log)

	// ── Context with cancellation on OS signal ─────────────────────────────────
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	// ── Dry-run mode (takes priority) ──────────────────────────────────────────
	if *dryRun {
		log.Info("dry-run mode: scanning only, no uploads or deletes")
		eng.DryRun(ctx)
		return nil
	}

	// ── Run-once mode ──────────────────────────────────────────────────────────
	if *runOnce {
		log.Info("run-once mode: executing single backup cycle")
		eng.Run(ctx)
		log.Info("run-once mode: done")
		return nil
	}

	// ── Web UI mode ────────────────────────────────────────────────────────────
	if *webAddr != "" {
		webSrv := web.NewWithHub(eng, stateDB, log, logHub)

		// Start the scheduler in background.
		sched := scheduler.New(log)
		if err := sched.Add(cfg.Scan.Schedule, ctx, eng.Run); err != nil {
			return fmt.Errorf("register schedule: %w", err)
		}
		sched.Start()

		log.Info("expiresync web mode",
			slog.String("addr", *webAddr),
			slog.String("schedule", cfg.Scan.Schedule),
		)

		// Start HTTP server in goroutine.
		go func() {
			if err := webSrv.Start(*webAddr); err != nil {
				log.Error("web server error", slog.String("error", err.Error()))
			}
		}()

		<-ctx.Done()
		log.Info("expiresync: shutting down (Ctrl+C again to force)")

		// Give running tasks 5 seconds to finish, then exit anyway.
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()

		sched.Stop()
		webSrv.Shutdown(shutdownCtx)
		log.Info("expiresync: shutdown complete")
		return nil
	}

	// ── Scheduled mode (CLI, no web) ───────────────────────────────────────────
	sched := scheduler.New(log)
	if err := sched.Add(cfg.Scan.Schedule, ctx, eng.Run); err != nil {
		return fmt.Errorf("register cron schedule %q: %w", cfg.Scan.Schedule, err)
	}

	sched.Start()
	log.Info("expiresync running", slog.String("schedule", cfg.Scan.Schedule))

	<-ctx.Done()
	log.Info("expiresync: shutdown signal received")
	stopCtx := sched.Stop()
	select {
	case <-stopCtx.Done():
		log.Info("expiresync: shutdown complete")
	case <-time.After(5 * time.Second):
		log.Warn("expiresync: shutdown timed out, exiting")
	}
	return nil
}
