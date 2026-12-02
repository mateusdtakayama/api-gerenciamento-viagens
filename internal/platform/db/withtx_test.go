package db_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/platform/db"
	"mplan/internal/platform/testdb"
)

// garageExists lê fora da transação: só o que foi confirmado aparece.
func garageExists(t *testing.T, g *pgxpool.Pool, code string) bool {
	t.Helper()
	var ok bool
	if err := g.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM garages WHERE code = $1)`, code).Scan(&ok); err != nil {
		t.Fatalf("garage %s: %v", code, err)
	}
	return ok
}

func cleanupGarages(t *testing.T, g *pgxpool.Pool, codes ...string) {
	t.Cleanup(func() {
		_, _ = g.Exec(context.Background(), `DELETE FROM garages WHERE code = ANY($1)`, codes)
	})
}

// Um deadlock na 1ª tentativa é repetido; o banco só guarda o efeito da 2ª.
func TestWithTx_RetriesDeadlockInFn(t *testing.T) {
	g := testdb.Pool(t)
	cleanupGarages(t, g, "TXA1", "TXA2")

	attempts := 0
	err := db.WithTx(context.Background(), g, func(tx pgx.Tx) error {
		attempts++
		code := map[int]string{1: "TXA1", 2: "TXA2"}[attempts]
		if _, err := tx.Exec(context.Background(), `INSERT INTO garages (code, name) VALUES ($1, 'tx')`, code); err != nil {
			return err
		}
		if attempts == 1 {
			return &pgconn.PgError{Code: "40P01", Message: "deadlock simulado"}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WithTx: %v", err)
	}
	if attempts != 2 {
		t.Errorf("tentativas = %d, want 2", attempts)
	}
	if garageExists(t, g, "TXA1") {
		t.Error("TXA1 gravada: o efeito da 1ª tentativa vazou")
	}
	if !garageExists(t, g, "TXA2") {
		t.Error("TXA2 ausente: o efeito da 2ª tentativa não foi confirmado")
	}
}

// O COMMIT também é repetido: um constraint trigger adiado falha com 40P01
// só no COMMIT da 1ª tentativa.
func TestWithTx_RetriesDeadlockOnCommit(t *testing.T) {
	g := testdb.Pool(t)
	cleanupGarages(t, g, "TXC1", "TXC2")
	testdb.Exec(t, g, `
		CREATE FUNCTION tx_test_fail_commit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.code = 'TXC1' THEN
				RAISE EXCEPTION 'deadlock simulado no commit' USING ERRCODE = 'deadlock_detected';
			END IF;
			RETURN NULL;
		END $$`)
	testdb.Exec(t, g, `
		CREATE CONSTRAINT TRIGGER tx_test_fail_commit AFTER INSERT ON garages
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION tx_test_fail_commit()`)
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = g.Exec(ctx, `DROP TRIGGER IF EXISTS tx_test_fail_commit ON garages`)
		_, _ = g.Exec(ctx, `DROP FUNCTION IF EXISTS tx_test_fail_commit()`)
	})

	attempts := 0
	err := db.WithTx(context.Background(), g, func(tx pgx.Tx) error {
		attempts++
		code := map[int]string{1: "TXC1", 2: "TXC2"}[attempts]
		_, err := tx.Exec(context.Background(), `INSERT INTO garages (code, name) VALUES ($1, 'tx')`, code)
		return err // a falha só aparece no COMMIT
	})
	if err != nil {
		t.Fatalf("WithTx: %v", err)
	}
	if attempts != 2 {
		t.Errorf("tentativas = %d, want 2", attempts)
	}
	if garageExists(t, g, "TXC1") || !garageExists(t, g, "TXC2") {
		t.Errorf("TXC1 = %v, TXC2 = %v; want só TXC2", garageExists(t, g, "TXC1"), garageExists(t, g, "TXC2"))
	}
}

// Um erro de regra volta na hora, sem nova tentativa, e desfaz a transação.
func TestWithTx_RuleErrorIsNotRetried(t *testing.T) {
	g := testdb.Pool(t)
	cleanupGarages(t, g, "TXR1")
	errRule := errors.New("regra")

	attempts := 0
	err := db.WithTx(context.Background(), g, func(tx pgx.Tx) error {
		attempts++
		if _, err := tx.Exec(context.Background(), `INSERT INTO garages (code, name) VALUES ('TXR1', 'tx')`); err != nil {
			return err
		}
		return errRule
	})
	if !errors.Is(err, errRule) || attempts != 1 {
		t.Fatalf("err = %v, tentativas = %d; want errRule e 1", err, attempts)
	}
	if garageExists(t, g, "TXR1") {
		t.Error("TXR1 gravada: a transação com erro foi confirmada")
	}
}

// O isolamento é pedido pela aplicação: vale mesmo quando o padrão da sessão
// é outro.
func TestWithTx_ReadCommittedExplicit(t *testing.T) {
	g := testdb.Pool(t)
	cfg := g.Config().Copy()
	cfg.ConnConfig.RuntimeParams["default_transaction_isolation"] = "serializable"
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)

	var outside, inside string
	if err := pool.QueryRow(context.Background(), `SHOW transaction_isolation`).Scan(&outside); err != nil {
		t.Fatalf("show fora: %v", err)
	}
	if outside != "serializable" {
		t.Fatalf("premissa: isolamento padrão = %q, want serializable", outside)
	}
	err = db.WithTx(context.Background(), pool, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SHOW transaction_isolation`).Scan(&inside)
	})
	if err != nil {
		t.Fatalf("WithTx: %v", err)
	}
	if inside != "read committed" {
		t.Errorf("isolamento na transação = %q, want read committed", inside)
	}
}
