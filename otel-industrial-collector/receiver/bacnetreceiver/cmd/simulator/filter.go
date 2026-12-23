package main

import (
	"context"
	"log/slog"
	"sync/atomic"
)

// shutdownFilter drops every record once shutdown has started. Closing the
// device closes the socket under the library's read loop, which logs a
// closed-connection error that is expected and only noise.
type shutdownFilter struct {
	next         slog.Handler
	shuttingDown *atomic.Bool
}

func newShutdownFilter(next slog.Handler, shuttingDown *atomic.Bool) slog.Handler {
	return &shutdownFilter{next: next, shuttingDown: shuttingDown}
}

func (f *shutdownFilter) Enabled(ctx context.Context, l slog.Level) bool {
	return !f.shuttingDown.Load() && f.next.Enabled(ctx, l)
}

func (f *shutdownFilter) Handle(ctx context.Context, r slog.Record) error {
	if f.shuttingDown.Load() {
		return nil
	}
	return f.next.Handle(ctx, r)
}

func (f *shutdownFilter) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &shutdownFilter{next: f.next.WithAttrs(attrs), shuttingDown: f.shuttingDown}
}

func (f *shutdownFilter) WithGroup(name string) slog.Handler {
	return &shutdownFilter{next: f.next.WithGroup(name), shuttingDown: f.shuttingDown}
}
