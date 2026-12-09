package main

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"dota-doggo/internal/config"
	"dota-doggo/internal/health"
	"dota-doggo/internal/jobs"
	"dota-doggo/internal/opendota"
	"dota-doggo/internal/service"
	"dota-doggo/internal/store/postgres"
	"dota-doggo/internal/telegram"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func runWorker(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	if cfg.DBMaxConns < 2 {
		return errors.New("worker requires DB_MAX_CONNS >= 2 (one dedicated lock session)")
	}
	api, err := opendota.New(opendota.Options{BaseURL: cfg.OpenDotaBaseURL, APIKey: cfg.OpenDotaAPIKey, MaxAttempts: cfg.OpenDotaMaxRetries, Backoff: cfg.RetryBackoff})
	if err != nil {
		return err
	}
	defer api.Close()
	tg, err := telegram.New(telegram.Options{Token: cfg.BotToken, BaseURL: cfg.TelegramBaseURL, ProxyURL: cfg.TelegramProxyURL, MaxAttempts: cfg.TelegramMaxRetries, Backoff: cfg.RetryBackoff})
	if err != nil {
		return err
	}
	defer tg.Close()
	// Reuse the validated pool and API clients across lock sessions. Only
	// cold startup needs schema validation and a Telegram identity check.
	var pool *pgxpool.Pool
	defer func() {
		if pool != nil {
			pool.Close()
		}
	}()
	connect := func() (*postgres.WorkerLock, error) {
		if pool == nil {
			var err error
			pool, err = openApplicationDB(ctx, cfg)
			if err != nil {
				return nil, err
			}
		}
		lockCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return postgres.LockWorker(lockCtx, pool)
	}

	wasActive := false
	for ctx.Err() == nil {
		guard, err := connect()
		if err == nil {
			err = runWorkerSession(ctx, cfg, log, pool, guard, api, tg, !wasActive)
			if !errors.Is(err, jobs.ErrLockLost) {
				return err
			}
			wasActive = true
		} else if !temporaryWorkerDBError(err) && !(wasActive && errors.Is(err, postgres.ErrWorkerActive)) {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if ctx.Err() == nil {
			const delay = 15 * time.Second
			log.Warn("worker waiting to reconnect to PostgreSQL", "error", err, "retry_in", delay)
			select {
			case <-time.After(delay):
			case <-ctx.Done():
			}
		}
	}
	return nil
}

// A rejected password or incompatible schema requires operator intervention.
func temporaryWorkerDBError(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "57P01", "57P02", "57P03", "53300": // shutdown, recovery, or connection limit
			return true
		default:
			return strings.HasPrefix(pgErr.Code, "08") // connection exception
		}
	}
	var networkErr net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &networkErr) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, driver.ErrBadConn) || errors.Is(err, pgconn.ErrConnClosed)
}

// A session owns all work until its goroutines stop and its connection is
// closed. The next session must obtain the advisory lock on a new connection.
func runWorkerSession(ctx context.Context, cfg config.Config, log *slog.Logger, pool *pgxpool.Pool, guard *postgres.WorkerLock, api *opendota.Client, tg *telegram.Client, firstSession bool) error {
	defer guard.Close()
	if firstSession {
		identityCtx, cancelIdentity := context.WithTimeout(ctx, time.Minute)
		me, err := tg.Me(identityCtx)
		cancelIdentity()
		if err != nil {
			return err
		}
		if !me.IsBot {
			return errors.New("Telegram token does not identify a bot")
		}
	}
	background, cancel := context.WithCancelCause(ctx)
	var wg sync.WaitGroup
	check := func(ctx context.Context) error {
		pingCtx, cancelPing := context.WithTimeout(ctx, 10*time.Second)
		defer cancelPing()
		if err := guard.Ping(pingCtx); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			lost := fmt.Errorf("%w: %v", jobs.ErrLockLost, err)
			cancel(lost)
			return lost
		}
		return nil
	}
	// The background monitor owns the lock check even while idle. An HTTP
	// probe has a shorter deadline; canceling a query on the dedicated pgx
	// session there could close the very connection holding the lock.
	monitor, err := health.Start(background, cfg.HealthAddr, "worker", pool.Ping)
	if err != nil {
		cancel(nil)
		return err
	}
	defer monitor.Close()
	wg.Go(func() {
		monitorWorker(background, cancel, check, 5*time.Second)
	})
	wg.Go(func() {
		runConstants(background, service.ConstantsCache{Repo: postgres.New(pool), API: api, Interval: cfg.ConstantsSyncInterval}, log)
	})
	defer func() { cancel(nil); wg.Wait() }()
	w := jobs.Worker{Pool: pool, API: api, Ranks: api, Sender: tg, Log: log, Check: func(ctx context.Context) error {
		err := check(ctx)
		if err == nil {
			monitor.Progress()
		}
		return err
	}, Secrets: []string{cfg.BotToken, cfg.OpenDotaAPIKey, cfg.DatabaseURL, cfg.TelegramProxyURL}}
	log.Info("worker started", "poll_interval", cfg.PollInterval)
	return (jobs.Runner{Cycle: func(ctx context.Context) error {
		monitor.Begin()
		err := w.Cycle(ctx)
		monitor.Complete(err, cfg.PollInterval)
		return err
	}, Interval: cfg.PollInterval, Log: log}).Run(background)
}

func monitorWorker(ctx context.Context, cancel context.CancelCauseFunc, check func(context.Context) error, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil {
				return
			}
			if err := check(ctx); err != nil {
				if ctx.Err() == nil {
					cancel(err)
				}
				return
			}
		}
	}
}
