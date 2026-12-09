package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"dota-doggo/internal/jobs"
	"dota-doggo/internal/store/postgres"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestWorkerMonitorCancelsOnLockLoss(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	done := make(chan struct{})
	go func() {
		monitorWorker(ctx, cancel, func(context.Context) error { return jobs.ErrLockLost }, time.Millisecond)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("monitor did not stop")
	}
	if !errors.Is(context.Cause(ctx), jobs.ErrLockLost) {
		t.Fatal(context.Cause(ctx))
	}
}
func TestWorkerMonitorDoesNotPingAfterShutdown(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(nil)
	monitorWorker(ctx, cancel, func(context.Context) error { t.Fatal("ping after shutdown"); return nil }, time.Millisecond)
}

func TestWorkerDBRetryClassification(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		retry bool
	}{
		{"SASL exchange timed out", fmt.Errorf("failed SASL auth: %w", context.DeadlineExceeded), true},
		{"connection refused", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}, true},
		{"server closed socket", io.ErrUnexpectedEOF, true},
		{"driver closed socket", pgconn.ErrConnClosed, true},
		{"server starting", &pgconn.PgError{Code: "57P03"}, true},
		{"server restarting", &pgconn.PgError{Code: "57P01"}, true},
		{"invalid password", &pgconn.PgError{Code: "28P01"}, false},
		{"database missing", &pgconn.PgError{Code: "3D000"}, false},
		{"incompatible schema", errors.New("incompatible PostgreSQL schema"), false},
		{"duplicate worker", postgres.ErrWorkerActive, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := temporaryWorkerDBError(fmt.Errorf("setup: %w", tc.err)); got != tc.retry {
				t.Fatalf("retry=%v, want %v", got, tc.retry)
			}
		})
	}
}
