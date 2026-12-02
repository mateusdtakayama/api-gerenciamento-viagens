package dispatch

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/kernel"
	"mplan/internal/platform/httpx"
	"mplan/internal/platform/testdb"
)

var sourceUpdatedAt = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

func createTripAt(t *testing.T, g *pgxpool.Pool, externalID string, dep time.Time) testdb.Trip {
	t.Helper()
	trip := testdb.Trip{
		ExternalID:         externalID,
		GarageCode:         "GAR01",
		LineCode:           "L100",
		OriginCode:         "BSB",
		DestinationCode:    "GYN",
		Departure:          dep,
		Arrival:            dep.Add(4 * time.Hour),
		DepartureLocalDate: time.Date(dep.Year(), dep.Month(), dep.Day(), 0, 0, 0, 0, time.UTC),
		Status:             kernel.StatusScheduled,
		SourceUpdatedAt:    sourceUpdatedAt,
	}
	testdb.InsertTrip(t, g, &trip)
	return trip
}

func insertAllocationRow(t *testing.T, g *pgxpool.Pool, trip testdb.Trip, driver, vehicle string) error {
	t.Helper()
	_, err := g.Exec(context.Background(), `
		INSERT INTO trip_allocations (trip_id, driver_registration, vehicle_prefix, departure, arrival)
		VALUES ($1, $2, $3, $4, $5)`, trip.ID, driver, vehicle, trip.Departure, trip.Arrival)
	return err
}

func mustAllocateTrip(t *testing.T, g *pgxpool.Pool, trip testdb.Trip) {
	t.Helper()
	if err := insertAllocationRow(t, g, trip, "12345", "40512"); err != nil {
		t.Fatalf("allocate %s: %v", trip.ExternalID, err)
	}
}

func reload(t *testing.T, g *pgxpool.Pool, trip testdb.Trip) testdb.Trip {
	t.Helper()
	got, ok := testdb.LoadTrip(t, g, trip.ExternalID)
	if !ok {
		t.Fatalf("reload trip %s: not found", trip.ExternalID)
	}
	return got
}

func countTripAllocations(t *testing.T, g *pgxpool.Pool, trip testdb.Trip) int {
	t.Helper()
	return testdb.CountAllocations(t, g, trip.ID)
}

func mustCancel(t *testing.T, g *pgxpool.Pool, externalID string) CancelResult {
	t.Helper()
	res, err := Cancel(context.Background(), g, externalID)
	if err != nil {
		t.Fatalf("Cancel(%s): %v", externalID, err)
	}
	return res
}

func TestCancel_AllocatedTrip(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTripAt(t, g, "V1", day)
	mustAllocateTrip(t, g, trip)
	// updated_at antigo e fixo: a asserção não depende de os relógios do
	// container e do processo Go estarem sincronizados.
	old := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	testdb.Exec(t, g, `UPDATE trips SET updated_at = $1 WHERE id = $2`, old, trip.ID)

	res := mustCancel(t, g, "V1")
	if res != (CancelResult{ExternalID: "V1", AllocationReleased: true}) {
		t.Fatalf("Cancel = %+v, want released", res)
	}
	got := reload(t, g, trip)
	if got.Status != kernel.StatusCancelled {
		t.Errorf("status = %s, want cancelled", got.Status)
	}
	if !got.UpdatedAt.After(old) {
		t.Errorf("updated_at = %v, want after %v", got.UpdatedAt, old)
	}
	if !got.SourceUpdatedAt.Equal(sourceUpdatedAt) {
		t.Errorf("source_updated_at = %v, want %v", got.SourceUpdatedAt, sourceUpdatedAt)
	}
	if n := countTripAllocations(t, g, trip); n != 0 {
		t.Errorf("allocations = %d, want 0", n)
	}
}

func TestCancel_UnallocatedTrip(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTripAt(t, g, "V1", day)

	if res := mustCancel(t, g, "V1"); res != (CancelResult{ExternalID: "V1"}) {
		t.Fatalf("Cancel = %+v, want not released", res)
	}
	if got := reload(t, g, trip); got.Status != kernel.StatusCancelled {
		t.Errorf("status = %s, want cancelled", got.Status)
	}
}

func TestCancel_AlreadyCancelledIsNoOp(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTripAt(t, g, "V1", day)
	mustAllocateTrip(t, g, trip)
	mustCancel(t, g, "V1")
	first := reload(t, g, trip)

	if res := mustCancel(t, g, "V1"); res != (CancelResult{ExternalID: "V1"}) {
		t.Fatalf("second Cancel = %+v, want not released", res)
	}
	got := reload(t, g, trip)
	if !got.UpdatedAt.Equal(first.UpdatedAt) || got.Status != kernel.StatusCancelled {
		t.Errorf("second cancel changed trip: %+v, was %+v", got, first)
	}
}

func TestCancel_NotFound(t *testing.T) {
	g := testdb.Pool(t)

	_, err := Cancel(context.Background(), g, "NOPE")
	var he *httpx.Error
	if !errors.As(toHTTP(err), &he) || he.Status != http.StatusNotFound || he.Code != "trip_not_found" {
		t.Fatalf("err = %v, want 404 trip_not_found", err)
	}
}

func TestCancel_FreesDriverAndVehicle(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTripAt(t, g, "V1", day)
	other := createTripAt(t, g, "V2", day)
	mustAllocateTrip(t, g, trip)
	if err := insertAllocationRow(t, g, other, "12345", "40512"); err == nil {
		t.Fatal("overlapping allocation before cancel: want constraint violation")
	}

	mustCancel(t, g, "V1")
	if err := insertAllocationRow(t, g, other, "12345", "40512"); err != nil {
		t.Fatalf("allocation after cancel: %v", err)
	}
}
