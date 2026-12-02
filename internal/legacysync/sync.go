// Package legacysync é o contexto da integração com o legado (ADR 0001): POST
// /sync/trips. As regras ficam em legacysync/domain; aqui ficam o caso de uso,
// o SQL (store.go) e a borda HTTP (http.go). A alocação pertence ao dispatch:
// este contexto só a revalida ou libera pelas funções publicadas
// dispatch.Revalidate e dispatch.ReleaseAllocation.
package legacysync

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/dispatch"
	"mplan/internal/kernel"
	"mplan/internal/legacysync/domain"
	"mplan/internal/platform/db"
)

const (
	StatusCreated      = "created"
	StatusUpdated      = "updated"
	StatusUnchanged    = "unchanged"
	StatusIgnoredStale = "ignored_stale"
	StatusFailed       = "failed"
)

// Outcome é o resultado de um item. Errs traz as falhas de negócio (o item
// vira failed); erros de infraestrutura voltam como error.
// ReleaseReason diz por que a alocação foi liberada: um erro de
// dispatch/domain (a regra que deixou de valer) ou
// domain.ErrReleasedByCancellation.
type Outcome struct {
	Status             string
	AllocationReleased bool
	Reactivated        bool
	ReleaseReason      error
	Errs               []*domain.ItemError
}

// SyncItem valida, traduz e grava um item do lote. minRest é o descanso
// mínimo do motorista, o mesmo da alocação, usado ao revalidar.
func SyncItem(ctx context.Context, pool *pgxpool.Pool, refs domain.References, in domain.TripInput, minRest time.Duration) (Outcome, error) {
	if errs := domain.Validate(in); len(errs) > 0 {
		return Outcome{Status: StatusFailed, Errs: errs}, nil
	}
	trip, errs := domain.Resolve(in, refs)
	if len(errs) > 0 {
		return Outcome{Status: StatusFailed, Errs: errs}, nil
	}
	return Apply(ctx, pool, trip, minRest)
}

// Apply grava uma viagem resolvida em uma transação própria. O lock de linha
// serializa versões concorrentes da mesma viagem e a decisão acontece sob o
// lock, então o maior updated_at vence.
func Apply(ctx context.Context, pool *pgxpool.Pool, t domain.Trip, minRest time.Duration) (Outcome, error) {
	var out Outcome
	err := db.WithTx(ctx, pool, func(tx pgx.Tx) error {
		var err error
		out, err = apply(ctx, tx, t, minRest)
		return err
	})
	if err != nil {
		return Outcome{}, err
	}
	return out, nil
}

func apply(ctx context.Context, tx pgx.Tx, t domain.Trip, minRest time.Duration) (Outcome, error) {
	id, cur, found, err := lockTrip(ctx, tx, t.ExternalID)
	if err != nil {
		return Outcome{}, err
	}
	if !found {
		inserted, err := insertTrip(ctx, tx, t)
		if err != nil {
			return Outcome{}, err
		}
		if inserted {
			return Outcome{Status: StatusCreated}, nil
		}
		// Outra transação inseriu antes: agora o FOR UPDATE espera por ela.
		id, cur, found, err = lockTrip(ctx, tx, t.ExternalID)
		if err != nil {
			return Outcome{}, err
		}
		if !found {
			return Outcome{}, fmt.Errorf("trip %s: not found after insert conflict", t.ExternalID)
		}
	}

	d := domain.Decide(cur, t)
	switch d.Kind {
	case domain.Unchanged:
		return Outcome{Status: StatusUnchanged}, nil
	case domain.Stale:
		return Outcome{Status: StatusIgnoredStale}, nil
	}

	out := Outcome{Status: StatusUpdated, Reactivated: d.Reactivated}
	// A alocação sai antes do UPDATE: assim o cascade da FK composta não tenta
	// mover um intervalo que violaria as exclusion constraints. Uma alocação
	// que passa na revalidação recebe o intervalo novo pelo cascade.
	switch d.Allocation {
	case domain.Release:
		if out.AllocationReleased, err = dispatch.ReleaseAllocation(ctx, tx, id); err != nil {
			return Outcome{}, err
		}
		if out.AllocationReleased {
			out.ReleaseReason = domain.ErrReleasedByCancellation
		}
	case domain.Revalidate:
		next := kernel.Interval{Departure: t.Departure, Arrival: t.Arrival}
		out.AllocationReleased, out.ReleaseReason, err = dispatch.Revalidate(ctx, tx, id, t.ExternalID, next, t.GarageCode, minRest)
		if err != nil {
			return Outcome{}, err
		}
	}
	if err := updateTrip(ctx, tx, id, t); err != nil {
		return Outcome{}, err
	}
	return out, nil
}
