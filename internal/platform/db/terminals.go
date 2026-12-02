package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TerminalZones lê o nome do fuso de cada terminal (código → fuso). A API lê
// uma vez na subida, depois das migrations, e valida com kernel.NewZones.
func TerminalZones(ctx context.Context, pool *pgxpool.Pool) (map[string]string, error) {
	rows, err := pool.Query(ctx, `SELECT code, timezone FROM terminals`)
	if err != nil {
		return nil, fmt.Errorf("db: load terminals: %w", err)
	}
	tzByCode := map[string]string{}
	var code, tz string
	_, err = pgx.ForEachRow(rows, []any{&code, &tz}, func() error {
		tzByCode[code] = tz
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("db: load terminals: %w", err)
	}
	return tzByCode, nil
}
