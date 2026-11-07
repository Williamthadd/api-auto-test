// Package logging builds the process-wide structured logger (log/slog).
package logging

import (
	"io"
	"log/slog"

	"github.com/williamthadd/api-auto-test/apps/api/internal/config"
)

// New returns a slog.Logger writing to w at the given level, as JSON or text.
func New(w io.Writer, level slog.Level, format string) *slog.Logger {
	opts := &slog.HandlerOptions{Level: level}
	if format == config.LogFormatJSON {
		return slog.New(slog.NewJSONHandler(w, opts))
	}
	return slog.New(slog.NewTextHandler(w, opts))
}
