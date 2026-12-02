package testdb_test

import (
	"context"
	"testing"
	"time"

	"mplan/internal/kernel"
	"mplan/internal/platform/testdb"
)

// Os instantes (timestamptz) e a data local (date) precisam voltar do banco
// iguais ao que foi gravado, e os defaults do banco precisam ser preenchidos.
func TestTripAndAllocationRoundTrip(t *testing.T) {
	g := testdb.Pool(t)
	dep := time.Date(2026, 12, 1, 23, 0, 0, 0, time.UTC)
	arr := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	src := time.Date(2026, 12, 1, 14, 5, 0, 0, time.UTC)

	trip := testdb.Trip{
		ExternalID:         "V20261201001",
		GarageCode:         "GAR01",
		LineCode:           "L1020",
		OriginCode:         "CBA",
		DestinationCode:    "GYN",
		Departure:          dep,
		Arrival:            arr,
		DepartureLocalDate: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		Status:             kernel.StatusScheduled,
		SourceUpdatedAt:    src,
	}
	testdb.InsertTrip(t, g, &trip)
	if trip.ID == 0 {
		t.Fatal("trip ID not populated")
	}
	testdb.InsertAllocation(t, g, trip, "12345", "40512")

	gotTrip, ok := testdb.LoadTrip(t, g, "V20261201001")
	if !ok {
		t.Fatal("trip not found")
	}
	var gotAlloc testdb.Allocation
	if err := g.QueryRow(context.Background(), `
		SELECT trip_id, driver_registration, vehicle_prefix, departure, arrival, allocated_at
		FROM trip_allocations WHERE trip_id = $1`, trip.ID).
		Scan(&gotAlloc.TripID, &gotAlloc.DriverRegistration, &gotAlloc.VehiclePrefix,
			&gotAlloc.Departure, &gotAlloc.Arrival, &gotAlloc.AllocatedAt); err != nil {
		t.Fatal(err)
	}

	if !gotTrip.Departure.Equal(dep) || !gotTrip.Arrival.Equal(arr) || !gotTrip.SourceUpdatedAt.Equal(src) {
		t.Errorf("trip instants changed: %+v", gotTrip)
	}
	if d := gotTrip.DepartureLocalDate.Format(time.DateOnly); d != "2026-12-01" {
		t.Errorf("departure_local_date = %s", d)
	}
	if gotTrip.ExternalID != "V20261201001" || gotTrip.Status != kernel.StatusScheduled || gotTrip.OriginCode != "CBA" {
		t.Errorf("trip fields = %+v", gotTrip)
	}
	if gotAlloc.DriverRegistration != "12345" || gotAlloc.VehiclePrefix != "40512" || !gotAlloc.Departure.Equal(dep) {
		t.Errorf("allocation = %+v", gotAlloc)
	}
	if gotAlloc.AllocatedAt.IsZero() || gotTrip.CreatedAt.IsZero() || gotTrip.UpdatedAt.IsZero() {
		t.Error("timestamps defaulted by the db must be set")
	}
}
