package domain

import (
	"testing"
	"time"

	"mplan/internal/kernel"
)

var (
	storedAt  = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	storedDep = time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	storedArr = time.Date(2026, 3, 10, 14, 0, 0, 0, time.UTC)
)

func stored(status kernel.TripStatus) Stored {
	return Stored{Status: status, SourceUpdatedAt: storedAt, Departure: storedDep, Arrival: storedArr, GarageCode: "GAR01"}
}

// next é a mesma viagem com updated_at um minuto mais novo.
func next(status kernel.TripStatus, change func(*Trip)) Trip {
	t := Trip{
		ExternalID: "V1", GarageCode: "GAR01", LineCode: "L100", OriginCode: "CBA", DestinationCode: "GYN",
		Departure: storedDep, Arrival: storedArr, Status: status, SourceUpdatedAt: storedAt.Add(time.Minute),
	}
	if change != nil {
		change(&t)
	}
	return t
}

func TestDecide(t *testing.T) {
	sched, canc := kernel.StatusScheduled, kernel.StatusCancelled
	tests := []struct {
		name string
		cur  Stored
		next Trip
		want Decision
	}{
		{"versão mais antiga: stale", stored(sched), next(sched, func(t *Trip) { t.SourceUpdatedAt = storedAt.Add(-time.Minute) }), Decision{Kind: Stale}},
		{"mesmo updated_at: unchanged", stored(sched), next(sched, func(t *Trip) { t.SourceUpdatedAt = storedAt }), Decision{Kind: Unchanged}},
		{"mesmo updated_at com conteúdo diferente: unchanged", stored(sched), next(sched, func(t *Trip) {
			t.SourceUpdatedAt = storedAt
			t.Departure = storedDep.Add(time.Hour)
		}), Decision{Kind: Unchanged}},
		{"scheduled mais antiga sobre cancelada: stale, não reativa", stored(canc), next(sched, func(t *Trip) { t.SourceUpdatedAt = storedAt.Add(-time.Minute) }), Decision{Kind: Stale}},
		{"mais nova sem mudança de horário: grava e mantém", stored(sched), next(sched, nil), Decision{Kind: Apply, Allocation: Keep}},
		{"só a linha muda: mantém", stored(sched), next(sched, func(t *Trip) { t.LineCode = "L200" }), Decision{Kind: Apply, Allocation: Keep}},
		{"mesmo instante em outro fuso: mantém", stored(sched), next(sched, func(t *Trip) {
			t.Departure = storedDep.In(time.FixedZone("-04", -4*3600))
		}), Decision{Kind: Apply, Allocation: Keep}},
		{"partida muda: revalida", stored(sched), next(sched, func(t *Trip) { t.Departure = storedDep.Add(30 * time.Minute) }), Decision{Kind: Apply, Allocation: Revalidate}},
		{"chegada muda: revalida", stored(sched), next(sched, func(t *Trip) { t.Arrival = storedArr.Add(30 * time.Minute) }), Decision{Kind: Apply, Allocation: Revalidate}},
		{"garagem muda: revalida", stored(sched), next(sched, func(t *Trip) { t.GarageCode = "GAR02" }), Decision{Kind: Apply, Allocation: Revalidate}},
		{"cancelamento: libera", stored(sched), next(canc, nil), Decision{Kind: Apply, Allocation: Release}},
		{"cancelamento com mudança de horário: libera", stored(sched), next(canc, func(t *Trip) { t.Departure = storedDep.Add(time.Hour) }), Decision{Kind: Apply, Allocation: Release}},
		{"cancelada → cancelada mais nova: grava", stored(canc), next(canc, nil), Decision{Kind: Apply, Allocation: Release}},
		{"cancelada → scheduled mais nova: reativa", stored(canc), next(sched, nil), Decision{Kind: Apply, Reactivated: true}},
		{"reativa com horário novo: só reativa (não há alocação)", stored(canc), next(sched, func(t *Trip) { t.Departure = storedDep.Add(time.Hour) }), Decision{Kind: Apply, Reactivated: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Decide(tt.cur, tt.next); got != tt.want {
				t.Errorf("Decide() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
