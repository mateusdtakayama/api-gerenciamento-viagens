package domain

import (
	"cmp"
	"slices"
	"time"

	"mplan/internal/kernel"
)

// Booking é uma viagem ocupando um motorista ou um veículo.
type Booking struct {
	ExternalID         string
	Departure, Arrival time.Time
}

func (b Booking) Interval() kernel.Interval {
	return kernel.Interval{Departure: b.Departure, Arrival: b.Arrival}
}

// Conflict diz qual regra a alocação viola (ErrDriverOverlap, ErrDriverRest ou
// ErrVehicleOverlap) e com qual viagem.
type Conflict struct {
	Rule error
	With string
}

// Check devolve todos os conflitos da alocação; uma lista vazia quer dizer que
// ela vale. A ordem é determinística: sobreposição do motorista → descanso do
// motorista → sobreposição do veículo e, dentro de cada regra, a viagem de
// partida mais cedo (no empate, o menor ExternalID). O primeiro conflito é o
// que a resposta destaca. O descanso vale nos dois lados e só para o
// motorista. As listas de entrada não são alteradas.
func Check(candidate Booking, driverTrips, vehicleTrips []Booking, minRest time.Duration) []Conflict {
	cand := candidate.Interval()
	var overlap, rest, vehicle []Booking
	for _, t := range driverTrips {
		if cand.Overlaps(t.Interval()) {
			overlap = append(overlap, t)
		} else if cand.Gap(t.Interval()) < minRest {
			rest = append(rest, t)
		}
	}
	for _, t := range vehicleTrips {
		if cand.Overlaps(t.Interval()) {
			vehicle = append(vehicle, t)
		}
	}
	var conflicts []Conflict
	for _, g := range []struct {
		rule  error
		trips []Booking
	}{{ErrDriverOverlap, overlap}, {ErrDriverRest, rest}, {ErrVehicleOverlap, vehicle}} {
		slices.SortFunc(g.trips, byDeparture)
		for _, t := range g.trips {
			conflicts = append(conflicts, Conflict{Rule: g.rule, With: t.ExternalID})
		}
	}
	return conflicts
}

func byDeparture(a, b Booking) int {
	return cmp.Or(a.Departure.Compare(b.Departure), cmp.Compare(a.ExternalID, b.ExternalID))
}
