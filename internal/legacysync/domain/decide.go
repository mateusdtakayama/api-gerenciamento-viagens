package domain

import (
	"time"

	"mplan/internal/kernel"
)

// Stored é o que a decisão precisa da versão gravada da viagem.
type Stored struct {
	Status          kernel.TripStatus
	SourceUpdatedAt time.Time
	Departure       time.Time
	Arrival         time.Time
	GarageCode      string
}

// Kind diz se a versão do legado é gravada.
type Kind int

const (
	// Apply: versão mais nova; é gravada.
	Apply Kind = iota
	// Unchanged: mesmo updated_at da gravada; nada é gravado.
	Unchanged
	// Stale: versão mais antiga; nada é gravado.
	Stale
)

// AllocationAction diz o que fazer com a alocação da viagem ao gravar.
type AllocationAction int

const (
	// Keep: a mudança não afeta a alocação.
	Keep AllocationAction = iota
	// Revalidate: partida, chegada ou garagem mudou; o dispatch decide se a
	// alocação ainda vale.
	Revalidate
	// Release: o legado cancelou a viagem; a alocação sai.
	Release
)

// Decision diz como aplicar uma versão do legado.
type Decision struct {
	Kind        Kind
	Reactivated bool
	Allocation  AllocationAction
}

// Decide aplica as regras do sync a uma versão de uma viagem já gravada
// (ADR 0004). O legado é a fonte da verdade:
//   - mesmo updated_at → Unchanged; mais antigo → Stale;
//   - scheduled sobre cancelada reativa a viagem (ela fica sem alocação);
//   - cancelamento libera a alocação;
//   - mudança de partida, chegada ou garagem pede a revalidação da alocação.
func Decide(cur Stored, next Trip) Decision {
	switch {
	case next.SourceUpdatedAt.Equal(cur.SourceUpdatedAt):
		return Decision{Kind: Unchanged}
	case next.SourceUpdatedAt.Before(cur.SourceUpdatedAt):
		return Decision{Kind: Stale}
	}
	d := Decision{Kind: Apply}
	switch {
	case next.Status == kernel.StatusCancelled:
		d.Allocation = Release
	case cur.Status == kernel.StatusCancelled:
		// Uma viagem cancelada não tem alocação: só reativa.
		d.Reactivated = true
	case !next.Departure.Equal(cur.Departure) || !next.Arrival.Equal(cur.Arrival) ||
		next.GarageCode != cur.GarageCode:
		d.Allocation = Revalidate
	}
	return d
}
