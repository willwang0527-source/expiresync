package scanner

import (
	"io"
	"log/slog"
)

// noopLogger returns a slog.Logger that discards all output, keeping test
// output clean.
func noopLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
