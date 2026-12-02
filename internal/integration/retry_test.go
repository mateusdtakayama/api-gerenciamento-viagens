package integration_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/dispatch"
	dispatchdomain "mplan/internal/dispatch/domain"
	"mplan/internal/kernel"
	"mplan/internal/legacysync"
	"mplan/internal/platform/testdb"
)

// failFirstCommit faz o primeiro COMMIT que tocar a tabela falhar com 40P01
// (deadlock_detected). O constraint trigger adiado roda no COMMIT; a sequence
// não volta no ROLLBACK, então só a 1ª tentativa falha. Devolve quantas vezes
// o trigger rodou.
func failFirstCommit(t *testing.T, pool *pgxpool.Pool, table string) func() int {
	t.Helper()
	testdb.Exec(t, pool, `CREATE SEQUENCE retry_test_calls`)
	testdb.Exec(t, pool, `
		CREATE FUNCTION retry_test_fail() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF nextval('retry_test_calls') = 1 THEN
				RAISE EXCEPTION 'deadlock simulado' USING ERRCODE = 'deadlock_detected';
			END IF;
			RETURN NULL;
		END $$`)
	testdb.Exec(t, pool, fmt.Sprintf(`
		CREATE CONSTRAINT TRIGGER retry_test_fail AFTER INSERT OR UPDATE OR DELETE ON %s
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION retry_test_fail()`, table))
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = pool.Exec(ctx, fmt.Sprintf(`DROP TRIGGER IF EXISTS retry_test_fail ON %s`, table))
		_, _ = pool.Exec(ctx, `DROP FUNCTION IF EXISTS retry_test_fail()`)
		_, _ = pool.Exec(ctx, `DROP SEQUENCE IF EXISTS retry_test_calls`)
	})
	return func() int {
		var n int
		if err := pool.QueryRow(context.Background(), `SELECT last_value FROM retry_test_calls`).Scan(&n); err != nil {
			t.Fatalf("retry_test_calls: %v", err)
		}
		return n
	}
}

// Os três caminhos de escrita repetem a transação depois de um deadlock no
// COMMIT, e a resposta é a da tentativa que deu certo.
func TestWritePathsRetryDeadlock(t *testing.T) {
	ctx := context.Background()
	assignment := dispatchdomain.Assignment{DriverRegistration: driver, VehiclePrefix: vehicle}

	t.Run("sync", func(t *testing.T) {
		pool := testdb.Pool(t)
		calls := failFirstCommit(t, pool, "trips")

		out, err := legacysync.Apply(ctx, pool, version(0, kernel.StatusScheduled), minRest)
		if err != nil || out.Status != legacysync.StatusCreated {
			t.Fatalf("Apply: out = %+v, err = %v; want created", out, err)
		}
		if n := calls(); n != 2 {
			t.Errorf("trigger rodou %d vezes, want 2 (uma por tentativa)", n)
		}
	})

	t.Run("alocação", func(t *testing.T) {
		pool := testdb.Pool(t)
		mustApply(t, ctx, pool, version(0, kernel.StatusScheduled))
		calls := failFirstCommit(t, pool, "trip_allocations")

		res, err := dispatch.Allocate(ctx, pool, externalID, assignment, minRest)
		if err != nil || res.Replaced {
			t.Fatalf("Allocate: res = %+v, err = %v", res, err)
		}
		if _, a := loadState(t, pool); a == nil || a.DriverRegistration != driver {
			t.Errorf("alocação = %+v, want motorista %s", a, driver)
		}
		if n := calls(); n != 2 {
			t.Errorf("trigger rodou %d vezes, want 2", n)
		}
	})

	t.Run("cancelamento", func(t *testing.T) {
		pool := testdb.Pool(t)
		mustApply(t, ctx, pool, version(0, kernel.StatusScheduled))
		if _, err := dispatch.Allocate(ctx, pool, externalID, assignment, minRest); err != nil {
			t.Fatalf("Allocate: %v", err)
		}
		calls := failFirstCommit(t, pool, "trips")

		res, err := dispatch.Cancel(ctx, pool, externalID)
		if err != nil || !res.AllocationReleased {
			t.Fatalf("Cancel: res = %+v, err = %v; want allocation_released", res, err)
		}
		trip, a := loadState(t, pool)
		if trip.Status != kernel.StatusCancelled || a != nil {
			t.Errorf("viagem = %+v, alocação = %+v; want cancelada sem alocação", trip, a)
		}
		if n := calls(); n != 2 {
			t.Errorf("trigger rodou %d vezes, want 2", n)
		}
	})
}
