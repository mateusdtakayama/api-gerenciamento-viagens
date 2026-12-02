// Package testdb sobe um PostgreSQL real (testcontainers) para testes de integração.
//
// Um container por pacote de teste, migrado uma única vez. Cada chamada a Pool
// limpa as tabelas transacionais (viagens e alocações); cadastros do seed ficam.
// O container é removido pelo reaper do testcontainers ao fim do processo.
package testdb

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"mplan/internal/platform/db"
)

const image = "postgres:16-alpine"

var (
	once    sync.Once
	shared  *pgxpool.Pool
	initErr error
)

func SkipIfShort(t testing.TB) {
	t.Helper()
	if testing.Short() {
		t.Skip("integration test: skipped in -short mode")
	}
}

// Pool devolve o pool do container do pacote, com as tabelas transacionais vazias.
func Pool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	SkipIfShort(t)

	once.Do(func() { shared, initErr = start() })
	if initErr != nil {
		t.Fatalf("testdb: %v", initErr)
	}
	if _, err := shared.Exec(context.Background(), `TRUNCATE trip_allocations, trips RESTART IDENTITY CASCADE`); err != nil {
		t.Fatalf("testdb: truncate: %v", err)
	}
	return shared
}

func start() (*pgxpool.Pool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	ctr, err := postgres.Run(ctx, image,
		postgres.WithDatabase("mplan_test"),
		postgres.WithUsername("mplan"),
		postgres.WithPassword("mplan"),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		return nil, err
	}
	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		return nil, err
	}
	pool, err := db.Open(ctx, dsn)
	if err != nil {
		return nil, err
	}
	if err := db.Migrate(ctx, pool); err != nil {
		return nil, err
	}
	return pool, nil
}
