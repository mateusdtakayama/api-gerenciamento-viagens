package dispatch

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/dispatch/domain"
	"mplan/internal/kernel"
	"mplan/internal/platform/db"
)

type CancelResult struct {
	ExternalID         string
	AllocationReleased bool
}

// Cancel cancela a viagem, mantendo-a no histórico, e libera motorista e
// veículo. É idempotente: cancelar de novo não muda nada. A alocação é apagada
// antes de mudar o status (mesmo padrão do sync).
func Cancel(ctx context.Context, pool *pgxpool.Pool, externalID string) (CancelResult, error) {
	var res CancelResult
	err := db.WithTx(ctx, pool, func(tx pgx.Tx) error {
		// WithTx pode repetir a transação: cada tentativa começa do zero.
		res = CancelResult{ExternalID: externalID}
		trip, found, err := lockTrip(ctx, tx, externalID)
		switch {
		case err != nil:
			return err
		case !found:
			return domain.TripNotFound(externalID)
		case trip.Status == kernel.StatusCancelled:
			return nil
		}
		if res.AllocationReleased, err = ReleaseAllocation(ctx, tx, trip.ID); err != nil {
			return err
		}
		return markCancelled(ctx, tx, trip.ID)
	})
	if err != nil {
		return CancelResult{}, err
	}
	return res, nil
}
