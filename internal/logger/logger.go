package logger

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/expiresync/internal/config"
)

// global is the package-level logger instance, set once via Init.
var global *slog.Logger

// Init creates and sets the global logger from the provided LoggingConfig.
// It must be called before any other function in this package.
func Init(cfg config.LoggingConfig) error {
	level, err := parseLevel(cfg.Level)
	if err != nil {
		return err
	}

	writer, err := openOutput(cfg.Output)
	if err != nil {
		return err
	}

	opts := &slog.HandlerOptions{Level: level}

	var handler slog.Handler
	switch strings.ToLower(cfg.Format) {
	case "text":
		handler = slog.NewTextHandler(writer, opts)
	default: // "json" and anything else
		handler = slog.NewJSONHandler(writer, opts)
	}

	global = slog.New(handler)
	slog.SetDefault(global)
	return nil
}

// Get returns the global logger. If Init has not been called, a default
// JSON logger writing to stdout is returned.
func Get() *slog.Logger {
	if global == nil {
		global = slog.New(slog.NewJSONHandler(os.Stdout, nil))
	}
	return global
}

// parseLevel converts a string level name to slog.Level.
func parseLevel(s string) (slog.Level, error) {
	switch strings.ToLower(s) {
	case "debug":
		return slog.LevelDebug, nil
	case "info", "":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, fmt.Errorf("logger: unknown level %q", s)
	}
}

// openOutput returns the io.Writer for the configured output destination.
// "stdout" and "" both map to os.Stdout; any other value is treated as a
// file path and opened (or created) in append mode.
func openOutput(output string) (io.Writer, error) {
	if output == "" || strings.ToLower(output) == "stdout" {
		return os.Stdout, nil
	}

	f, err := os.OpenFile(output, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("logger: open log file %q: %w", output, err)
	}
	return f, nil
}
