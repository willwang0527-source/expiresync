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

// primaryWriter holds the initial writer so we can combine it with extra writers.
var primaryWriter io.Writer

// logLevel holds the configured level for reuse when rebuilding the handler.
var logLevel slog.Level

// logFormat holds "json" or "text".
var logFormat string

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

	primaryWriter = writer
	logLevel = level
	logFormat = strings.ToLower(cfg.Format)

	global = buildLogger(writer)
	slog.SetDefault(global)
	return nil
}

// AddWriter adds an additional io.Writer that receives all log output.
// This is used to feed the Web UI's SSE log stream.
// Must be called after Init.
func AddWriter(extra io.Writer) {
	combined := io.MultiWriter(primaryWriter, extra)
	global = buildLogger(combined)
	slog.SetDefault(global)
}

// Get returns the global logger. If Init has not been called, a default
// JSON logger writing to stdout is returned.
func Get() *slog.Logger {
	if global == nil {
		global = slog.New(slog.NewJSONHandler(os.Stdout, nil))
	}
	return global
}

func buildLogger(w io.Writer) *slog.Logger {
	opts := &slog.HandlerOptions{Level: logLevel}
	var handler slog.Handler
	switch logFormat {
	case "text":
		handler = slog.NewTextHandler(w, opts)
	default:
		handler = slog.NewJSONHandler(w, opts)
	}
	return slog.New(handler)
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
