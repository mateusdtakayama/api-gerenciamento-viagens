package db

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// Testes do laço de retry, sem banco. O WithTx real fica em withtx_test.go.

var errRule = errors.New("regra de negócio")

func pgErr(code string) error {
	return fmt.Errorf("allocate: %w", &pgconn.PgError{Code: code}) // embrulhado, como nos casos de uso
}

// captureLog troca o logger padrão durante o teste e devolve o que foi escrito.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// script devolve um run que responde os erros na ordem e conta as chamadas.
func script(errs ...error) (func() error, *int) {
	calls := 0
	return func() error {
		calls++
		if calls > len(errs) {
			return errors.New("chamada a mais")
		}
		return errs[calls-1]
	}, &calls
}

func TestRetry(t *testing.T) {
	tests := []struct {
		name      string
		errs      []error
		wantCalls int
		wantErr   error // nil = sucesso
		wantCode  string
	}{
		{"sucesso de primeira", []error{nil}, 1, nil, ""},
		{"deadlock e depois sucesso", []error{pgErr(codeDeadlock), nil}, 2, nil, ""},
		{"serialização duas vezes e depois sucesso", []error{pgErr(codeSerialization), pgErr(codeSerialization), nil}, 3, nil, ""},
		{"três deadlocks: devolve o último", []error{pgErr(codeDeadlock), pgErr(codeSerialization), pgErr(codeDeadlock)}, 3, nil, codeDeadlock},
		{"erro de regra não se repete", []error{errRule}, 1, errRule, ""},
		{"unique_violation não se repete", []error{pgErr("23505")}, 1, nil, "23505"},
		{"erro de regra depois de um deadlock", []error{pgErr(codeDeadlock), errRule}, 2, errRule, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run, calls := script(tt.errs...)
			err := retry(context.Background(), run)
			if *calls != tt.wantCalls {
				t.Errorf("chamadas = %d, want %d", *calls, tt.wantCalls)
			}
			switch {
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("err = %v, want %v", err, tt.wantErr)
				}
			case tt.wantCode != "":
				var pe *pgconn.PgError
				if !errors.As(err, &pe) || pe.Code != tt.wantCode {
					t.Errorf("err = %v, want PgError %s", err, tt.wantCode)
				}
				// O erro devolvido é o da última chamada.
				if err != tt.errs[len(tt.errs)-1] {
					t.Errorf("err = %v, want o erro da última tentativa", err)
				}
			default:
				if err != nil {
					t.Errorf("err = %v, want nil", err)
				}
			}
		})
	}
}

func TestRetry_Logs(t *testing.T) {
	buf := captureLog(t)
	run, _ := script(pgErr(codeDeadlock), pgErr(codeSerialization), pgErr(codeDeadlock))
	_ = retry(context.Background(), run)

	out := buf.String()
	for _, want := range []string{
		`level=WARN msg="db: retrying transaction" attempt=2 code=40P01`,
		`level=WARN msg="db: retrying transaction" attempt=3 code=40001`,
		`level=WARN msg="db: transaction retries exhausted" attempts=3 code=40P01`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log sem %q:\n%s", want, out)
		}
	}
}

func TestRetry_ContextCancelledBeforeFirstAttempt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	run, calls := script(nil)
	if err := retry(ctx, run); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if *calls != 0 {
		t.Errorf("chamadas = %d, want 0", *calls)
	}
}

func TestRetry_ContextCancelledDuringBackoff(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	run := func() error {
		calls++
		cancel() // o ctx acaba logo depois da falha, antes da espera
		return pgErr(codeDeadlock)
	}
	if err := retry(ctx, run); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if calls != 1 {
		t.Errorf("chamadas = %d, want 1", calls)
	}
}

func TestBackoff(t *testing.T) {
	for attempt := 1; attempt < maxAttempts; attempt++ {
		lo := time.Duration(attempt) * backoffStep
		hi := lo + backoffStep
		for range 200 {
			if d := backoff(attempt); d < lo || d >= hi {
				t.Fatalf("backoff(%d) = %v, want [%v, %v)", attempt, d, lo, hi)
			}
		}
	}
}

func TestRetryable(t *testing.T) {
	tests := []struct {
		err  error
		want bool
	}{
		{nil, false},
		{errRule, false},
		{&pgconn.PgError{Code: codeDeadlock}, true},
		{pgErr(codeSerialization), true},
		{pgErr("23P01"), false},
	}
	for _, tt := range tests {
		if _, got := retryable(tt.err); got != tt.want {
			t.Errorf("retryable(%v) = %v, want %v", tt.err, got, tt.want)
		}
	}
}
