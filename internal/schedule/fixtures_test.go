package schedule

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/kernel"
	"mplan/internal/platform/testdb"
)

// Fixtures comuns aos testes do contexto: a escala diária, o export e a
// leitura usam a mesma viagem gravada como o sync gravaria.

var sourceUpdatedAt = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

type fixture struct {
	id, garage, origin, dest string
	depLocal, arrLocal       string
	status                   kernel.TripStatus
}

func createTrip(t *testing.T, g *pgxpool.Pool, f fixture) testdb.Trip {
	t.Helper()
	oLoc, dLoc := testdb.TerminalLocation(t, g, f.origin), testdb.TerminalLocation(t, g, f.dest)
	dep, err := kernel.ToUTC(f.depLocal, oLoc)
	if err != nil {
		t.Fatalf("departure %s: %v", f.depLocal, err)
	}
	arr, err := kernel.ToUTC(f.arrLocal, dLoc)
	if err != nil {
		t.Fatalf("arrival %s: %v", f.arrLocal, err)
	}
	status := f.status
	if status == "" {
		status = kernel.StatusScheduled
	}
	trip := testdb.Trip{
		ExternalID:         f.id,
		GarageCode:         f.garage,
		LineCode:           "L1020",
		OriginCode:         f.origin,
		DestinationCode:    f.dest,
		Departure:          dep,
		Arrival:            arr,
		DepartureLocalDate: kernel.LocalDate(dep, oLoc),
		Status:             status,
		SourceUpdatedAt:    sourceUpdatedAt,
	}
	testdb.InsertTrip(t, g, &trip)
	return trip
}

func allocate(t *testing.T, g *pgxpool.Pool, trip testdb.Trip) {
	t.Helper()
	testdb.InsertAllocation(t, g, trip, "12345", "40512")
}

func cancel(t *testing.T, g *pgxpool.Pool, trip testdb.Trip) {
	t.Helper()
	testdb.Exec(t, g, `DELETE FROM trip_allocations WHERE trip_id = $1`, trip.ID)
	testdb.Exec(t, g, `UPDATE trips SET status = $1 WHERE id = $2`, kernel.StatusCancelled, trip.ID)
}
