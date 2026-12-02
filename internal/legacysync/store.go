package legacysync

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/kernel"
	"mplan/internal/legacysync/domain"
)

// Funções SQL do contexto. As escritas recebem a transação aberta pelo caso de
// uso; nenhuma decide regra de negócio.

// loadReferences monta os cadastros que Resolve consulta: os fusos carregados
// na subida da API e as garagens, lidas a cada lote.
func loadReferences(ctx context.Context, pool *pgxpool.Pool, zones kernel.Zones) (domain.References, error) {
	refs := domain.References{Zones: zones, Garages: map[string]bool{}}
	rows, err := pool.Query(ctx, `SELECT code FROM garages`)
	if err != nil {
		return domain.References{}, fmt.Errorf("load garages: %w", err)
	}
	var code string
	_, err = pgx.ForEachRow(rows, []any{&code}, func() error {
		refs.Garages[code] = true
		return nil
	})
	if err != nil {
		return domain.References{}, fmt.Errorf("load garages: %w", err)
	}
	return refs, nil
}

// lockTrip trava a viagem. É o lock que serializa versões concorrentes da
// mesma viagem.
func lockTrip(ctx context.Context, tx pgx.Tx, externalID string) (int64, domain.Stored, bool, error) {
	var (
		id int64
		st domain.Stored
	)
	err := tx.QueryRow(ctx, `
		SELECT id, status, source_updated_at, departure, arrival, garage_code
		FROM trips WHERE external_id = $1 FOR UPDATE`, externalID).
		Scan(&id, &st.Status, &st.SourceUpdatedAt, &st.Departure, &st.Arrival, &st.GarageCode)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, domain.Stored{}, false, nil
	}
	if err != nil {
		return 0, domain.Stored{}, false, fmt.Errorf("lock trip %s: %w", externalID, err)
	}
	return id, st, true, nil
}

// insertTrip devolve false quando o external_id já existe (inserção concorrente).
func insertTrip(ctx context.Context, tx pgx.Tx, t domain.Trip) (bool, error) {
	var id int64
	err := tx.QueryRow(ctx, `
		INSERT INTO trips (external_id, garage_code, line_code, origin_code, destination_code,
			departure, arrival, departure_local_date, status, source_updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (external_id) DO NOTHING
		RETURNING id`,
		t.ExternalID, t.GarageCode, t.LineCode, t.OriginCode, t.DestinationCode,
		t.Departure, t.Arrival, t.DepartureLocalDate, t.Status, t.SourceUpdatedAt,
	).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil // DO NOTHING: outra transação inseriu antes
	}
	if err != nil {
		return false, fmt.Errorf("insert trip %s: %w", t.ExternalID, err)
	}
	return true, nil
}

func updateTrip(ctx context.Context, tx pgx.Tx, id int64, t domain.Trip) error {
	_, err := tx.Exec(ctx, `
		UPDATE trips SET garage_code = $1, line_code = $2, origin_code = $3, destination_code = $4,
			departure = $5, arrival = $6, departure_local_date = $7, status = $8,
			source_updated_at = $9, updated_at = now()
		WHERE id = $10`,
		t.GarageCode, t.LineCode, t.OriginCode, t.DestinationCode,
		t.Departure, t.Arrival, t.DepartureLocalDate, t.Status, t.SourceUpdatedAt, id,
	)
	if err != nil {
		return fmt.Errorf("update trip %s: %w", t.ExternalID, err)
	}
	return nil
}
