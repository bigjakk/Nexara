package db

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// startupAttempts bounds how long startup waits for the database: 30 tries, the
// wait between them doubling from 1 s to 5 s, 137 s in all. An orchestrator such
// as Docker Swarm or Kubernetes does not order service startup, and a database
// that is restarting or full (too many clients) comes back.
const startupAttempts = 30

// ConnectWithRetry attempts to connect to PostgreSQL, retrying with exponential
// backoff. This is necessary for orchestrators like Docker Swarm and Kubernetes
// where service startup order is not guaranteed.
func ConnectWithRetry(ctx context.Context, databaseURL string, logger *slog.Logger) (*pgxpool.Pool, error) {
	var pool *pgxpool.Pool
	lastFull := new(atomic.Int64) // one "no free slot" line a minute across the retries
	err := retryConnect(ctx, logger, "pool", func() (bool, error) {
		p, err := newAppPool(ctx, databaseURL, logger, lastFull)
		if err != nil {
			return true, err
		}
		if err := p.Ping(ctx); err != nil {
			p.Close()
			return true, fmt.Errorf("ping failed: %w", err)
		}
		pool = p
		return false, nil
	})
	if err != nil {
		return nil, err
	}
	return pool, nil
}

// retryConnect calls try until it succeeds, fails with an error it reports will
// not pass, or has failed startupAttempts times. try returns its error as it may
// be logged.
func retryConnect(ctx context.Context, logger *slog.Logger, conn string, try func() (retryable bool, err error)) error {
	backoff := time.Second
	for attempt := 1; ; attempt++ {
		retryable, err := try()
		if err == nil {
			if attempt > 1 {
				logger.Info("connected to database", "connection", conn, "attempt", attempt)
			}
			return nil
		}
		if !retryable {
			return err
		}
		if attempt == startupAttempts {
			return fmt.Errorf("database not reachable after %d attempts: %w", startupAttempts, err)
		}

		logger.Warn("database not ready, retrying...", "connection", conn, "attempt", attempt, "backoff", backoff, "error", err)

		select {
		case <-ctx.Done():
			return fmt.Errorf("context cancelled waiting for database: %w", ctx.Err())
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, 5*time.Second)
	}
}
