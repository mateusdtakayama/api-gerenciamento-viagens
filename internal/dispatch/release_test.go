package dispatch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/dispatch/domain"
	"mplan/internal/kernel"
	"mplan/internal/platform/testdb"
)

// revalidateIn roda Revalidate numa transação, como o sync faz, e devolve o
// resultado. A viagem do banco não muda: o sync só faz o UPDATE depois.
func revalidateIn(t *testing.T, g *pgxpool.Pool, trip testdb.Trip, next kernel.Interval, garage string) (bool, error) {
	t.Helper()
	var (
		released bool
		reason   error
	)
	err := pgx.BeginFunc(context.Background(), g, func(tx pgx.Tx) error {
		var err error
		released, reason, err = Revalidate(context.Background(), tx, trip.ID, trip.ExternalID, next, garage, minRest)
		return err
	})
	if err != nil {
		t.Fatalf("Revalidate(%s): %v", trip.ExternalID, err)
	}
	return released, reason
}

func shifted(trip testdb.Trip, d time.Duration) kernel.Interval {
	return kernel.Interval{Departure: trip.Departure.Add(d), Arrival: trip.Arrival.Add(d)}
}

func TestRevalidate_NoAllocation(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTrip(t, g, "V1", day, day.Add(4*h))

	released, reason := revalidateIn(t, g, trip, shifted(trip, h), "GAR01")

	if released || reason != nil {
		t.Errorf("Revalidate = %v, %v; want false, nil", released, reason)
	}
}

// Ainda cabe: a alocação fica, e o intervalo dela ainda é o antigo até o
// UPDATE da viagem (o cascade leva o novo).
func TestRevalidate_KeepsValidAllocation(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTrip(t, g, "V1", day, day.Add(4*h))
	seedAllocation(t, g, trip, "12345", "40512")
	// A própria alocação de V1 não conta como conflito.
	released, reason := revalidateIn(t, g, trip, shifted(trip, 30*m), "GAR01")

	if released || reason != nil {
		t.Fatalf("Revalidate = %v, %v; want kept", released, reason)
	}
	assertAllocation(t, allocationOf(t, g, trip), trip, "12345", "40512")
}

func TestRevalidate_ReleasesWithReason(t *testing.T) {
	tests := []struct {
		name     string
		other    func(t *testing.T, g *pgxpool.Pool) // ocupa o motorista ou o veículo
		next     func(trip testdb.Trip) kernel.Interval
		garage   string
		wantRule error
		wantWith string
	}{
		{"motorista sobreposto", func(t *testing.T, g *pgxpool.Pool) {
			seedAllocation(t, g, createTrip(t, g, "OTHER", day.Add(6*h), day.Add(9*h)), "12345", "40513")
		}, func(trip testdb.Trip) kernel.Interval { return shifted(trip, 3*h) }, "GAR01", domain.ErrDriverOverlap, "OTHER"},
		{"descanso do motorista", func(t *testing.T, g *pgxpool.Pool) {
			seedAllocation(t, g, createTrip(t, g, "OTHER", day.Add(12*h), day.Add(14*h)), "12345", "40513")
		}, func(trip testdb.Trip) kernel.Interval { return shifted(trip, 2*h) }, "GAR01", domain.ErrDriverRest, "OTHER"},
		{"veículo sobreposto", func(t *testing.T, g *pgxpool.Pool) {
			seedAllocation(t, g, createTrip(t, g, "OTHER", day.Add(6*h), day.Add(9*h)), "23456", "40512")
		}, func(trip testdb.Trip) kernel.Interval { return shifted(trip, 3*h) }, "GAR01", domain.ErrVehicleOverlap, "OTHER"},
		{"motorista de outra garagem", func(*testing.T, *pgxpool.Pool) {},
			func(trip testdb.Trip) kernel.Interval { return shifted(trip, 0) }, "GAR02", domain.ErrDriverGarageMismatch, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := testdb.Pool(t)
			trip := createTrip(t, g, "V1", day, day.Add(4*h))
			seedAllocation(t, g, trip, "12345", "40512")
			tt.other(t, g)

			released, reason := revalidateIn(t, g, trip, tt.next(trip), tt.garage)

			if !released || !errors.Is(reason, tt.wantRule) {
				t.Fatalf("Revalidate = %v, %v; want released by %v", released, reason, tt.wantRule)
			}
			if tt.wantWith != "" && !strings.Contains(reason.Error(), tt.wantWith) {
				t.Errorf("reason = %q, deveria citar %s", reason.Error(), tt.wantWith)
			}
			if got := allocationOf(t, g, trip); got != nil {
				t.Errorf("allocation = %+v, want released", got)
			}
		})
	}
}

// O veículo de outra garagem também libera, mesmo com o motorista da garagem
// nova (o motorista é checado primeiro, como na alocação).
func TestRevalidate_VehicleFromOtherGarage(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTrip(t, g, "V1", day, day.Add(4*h))
	seedAllocation(t, g, trip, "12345", "40512")
	// Move o motorista para GAR02 só neste teste; o veículo fica em GAR01.
	testdb.Exec(t, g, `UPDATE drivers SET garage_code = 'GAR02' WHERE registration = '12345'`)
	t.Cleanup(func() {
		testdb.Exec(t, g, `UPDATE drivers SET garage_code = 'GAR01' WHERE registration = '12345'`)
	})

	released, reason := revalidateIn(t, g, trip, shifted(trip, 0), "GAR02")

	if !released || !errors.Is(reason, domain.ErrVehicleGarageMismatch) {
		t.Fatalf("Revalidate = %v, %v; want released by vehicle garage", released, reason)
	}
}

// Com motorista e veículo de outra garagem, o motivo mostrado é o do
// motorista: o primeiro da lista.
func TestRevalidate_BothFromOtherGarageReportsDriver(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTrip(t, g, "V1", day, day.Add(4*h))
	seedAllocation(t, g, trip, "12345", "40512")

	released, reason := revalidateIn(t, g, trip, shifted(trip, 0), "GAR02")

	if code, _ := ErrorCode(reason); !released || code != "driver_garage_mismatch" {
		t.Fatalf("Revalidate = %v, %v (code %q); want released by driver garage", released, reason, code)
	}
	if want := "driver 12345 belongs to garage GAR01, trip belongs to GAR02"; reason.Error() != want {
		t.Errorf("reason = %q, want %q", reason.Error(), want)
	}
}

func TestErrorCode(t *testing.T) {
	if code, ok := ErrorCode(domain.Conflict{Rule: domain.ErrDriverRest, With: "V2"}.Err()); !ok || code != "driver_rest_violation" {
		t.Errorf("ErrorCode(rest) = %q, %v", code, ok)
	}
	if code, ok := ErrorCode(errors.New("db down")); ok || code != "" {
		t.Errorf("ErrorCode(infra) = %q, %v; want \"\", false", code, ok)
	}
}
