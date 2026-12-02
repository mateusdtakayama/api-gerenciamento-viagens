package db

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	maxAttempts = 3
	backoffStep = 10 * time.Millisecond
)

// Códigos SQLSTATE que o retry repete: a transação perdeu uma disputa e pode
// dar certo se rodar de novo.
const (
	codeDeadlock      = "40P01" // deadlock_detected
	codeSerialization = "40001" // serialization_failure
)

// WithTx roda fn numa transação READ COMMITTED (ADR 0005). Um deadlock ou uma
// falha de serialização, em fn ou no COMMIT, repete a transação inteira, até
// maxAttempts tentativas no total. Qualquer outro erro, inclusive um erro de
// regra devolvido por fn, volta na hora. fn precisa reescrever o próprio
// resultado a cada chamada: só a última tentativa vale.
func WithTx(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	opts := pgx.TxOptions{IsoLevel: pgx.ReadCommitted}
	return retry(ctx, func() error {
		return pgx.BeginTxFunc(ctx, pool, opts, fn)
	})
}

// retry chama run até ele dar certo, devolver um erro que não se repete ou
// esgotar as tentativas. Entre as tentativas, espera backoff(tentativa) ou o
// fim do ctx, o que vier antes.
func retry(ctx context.Context, run func() error) error {
	var err error
	for attempt := 1; ; attempt++ {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		err = run()
		code, ok := retryable(err)
		if !ok {
			return err
		}
		if attempt == maxAttempts {
			slog.WarnContext(ctx, "db: transaction retries exhausted", "attempts", attempt, "code", code, "err", err)
			return err
		}
		wait := backoff(attempt)
		slog.WarnContext(ctx, "db: retrying transaction", "attempt", attempt+1, "code", code, "backoff", wait)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// retryable devolve o SQLSTATE quando err (mesmo embrulhado) é um deadlock ou
// uma falha de serialização.
func retryable(err error) (string, bool) {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return "", false
	}
	switch pgErr.Code {
	case codeDeadlock, codeSerialization:
		return pgErr.Code, true
	}
	return "", false
}

// backoff cresce com a tentativa; o jitter em [0, backoffStep) separa
// transações que falharam juntas.
func backoff(attempt int) time.Duration {
	return time.Duration(attempt)*backoffStep + rand.N(backoffStep)
}
