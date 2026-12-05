package main

import (
	"bytes"
	"context"
	"log/slog"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestShutdownFilterDropsRecordsAfterShutdown(t *testing.T) {
	var buf bytes.Buffer
	var shuttingDown atomic.Bool
	log := slog.New(newShutdownFilter(slog.NewTextHandler(&buf, nil), &shuttingDown))

	log.Error("before shutdown")
	shuttingDown.Store(true)
	log.Error("after shutdown")

	assert.Contains(t, buf.String(), "before shutdown")
	assert.NotContains(t, buf.String(), "after shutdown")
}

func TestShutdownFilterKeepsAttrsAndGroups(t *testing.T) {
	var buf bytes.Buffer
	var shuttingDown atomic.Bool
	h := newShutdownFilter(slog.NewTextHandler(&buf, nil), &shuttingDown).WithAttrs([]slog.Attr{slog.String("k", "v")}).WithGroup("g")
	assert.True(t, h.Enabled(context.Background(), slog.LevelError))
	shuttingDown.Store(true)
	assert.False(t, h.Enabled(context.Background(), slog.LevelError))
}
