package schedule

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/kernel"
	"mplan/internal/platform/testdb"
	"mplan/internal/schedule/domain"
)

var D = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

func mustQuery(t *testing.T, g *pgxpool.Pool, garage string, date time.Time) []domain.Trip {
	t.Helper()
	got, err := ForGarageDate(context.Background(), g, testdb.Zones(t, g), garage, date)
	if err != nil {
		t.Fatalf("ForGarageDate(%s, %s): %v", garage, date.Format("2006-01-02"), err)
	}
	return got
}

func ids(trips []domain.Trip) []string {
	out := make([]string, len(trips))
	for i, tr := range trips {
		out[i] = tr.ExternalID
	}
	return out
}

func assertIDs(t *testing.T, trips []domain.Trip, want ...string) {
	t.Helper()
	got := ids(trips)
	if len(got) != len(want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ids = %v, want %v", got, want)
		}
	}
}

func TestForGarageDate_GarageNotFound(t *testing.T) {
	g := testdb.Pool(t)

	for _, code := range []string{"NOPE", "gar01"} {
		got, err := ForGarageDate(context.Background(), g, testdb.Zones(t, g), code, D)
		if !errors.Is(err, domain.ErrGarageNotFound) {
			t.Errorf("%s: err = %v, want ErrGarageNotFound", code, err)
		}
		if got != nil {
			t.Errorf("%s: trips = %v, want nil", code, got)
		}
	}
}

func TestForGarageDate_GarageWithoutTrips(t *testing.T) {
	g := testdb.Pool(t)
	// Viagem de outra garagem na mesma data não pode vazar para a GAR02.
	createTrip(t, g, fixture{id: "V1", garage: "GAR01", origin: "BSB", dest: "GYN",
		depLocal: "2026-12-01T10:00:00", arrLocal: "2026-12-01T14:00:00"})

	got := mustQuery(t, g, "GAR02", D)
	if got == nil || len(got) != 0 {
		t.Fatalf("trips = %#v, want empty non-nil slice", got)
	}
}

func TestForGarageDate_FiltersByGarageAndLocalDate(t *testing.T) {
	g := testdb.Pool(t)
	createTrip(t, g, fixture{id: "PREV", garage: "GAR01", origin: "BSB", dest: "GYN",
		depLocal: "2026-11-30T10:00:00", arrLocal: "2026-11-30T14:00:00"})
	createTrip(t, g, fixture{id: "DAY1", garage: "GAR01", origin: "BSB", dest: "GYN",
		depLocal: "2026-12-01T08:00:00", arrLocal: "2026-12-01T12:00:00"})
	createTrip(t, g, fixture{id: "DAY2", garage: "GAR01", origin: "FOR", dest: "BSB",
		depLocal: "2026-12-01T15:00:00", arrLocal: "2026-12-01T18:00:00"})
	createTrip(t, g, fixture{id: "NEXT", garage: "GAR01", origin: "BSB", dest: "GYN",
		depLocal: "2026-12-02T10:00:00", arrLocal: "2026-12-02T14:00:00"})
	createTrip(t, g, fixture{id: "OTHER", garage: "GAR02", origin: "CBA", dest: "PVH",
		depLocal: "2026-12-01T09:00:00", arrLocal: "2026-12-01T19:00:00"})

	assertIDs(t, mustQuery(t, g, "GAR01", D), "DAY1", "DAY2")
}

func TestForGarageDate_CrossesMidnightAndTimezones(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTrip(t, g, fixture{id: "V20261201001", garage: "GAR01", origin: "CBA", dest: "GYN",
		depLocal: "2026-12-01T20:00:00", arrLocal: "2026-12-02T11:00:00"})

	got := mustQuery(t, g, "GAR01", D)
	assertIDs(t, got, "V20261201001")
	tr := got[0]
	if tr.LineCode != "L1020" || tr.Origin != "CBA" || tr.Destination != "GYN" || tr.Status != kernel.StatusScheduled {
		t.Errorf("trip = %+v", tr)
	}

	if name := tr.Departure.Location().String(); name != "America/Cuiaba" {
		t.Errorf("departure location = %s, want America/Cuiaba", name)
	}
	if w := tr.Departure.Format("2006-01-02T15:04:05"); w != "2026-12-01T20:00:00" {
		t.Errorf("departure wall = %s, want 2026-12-01T20:00:00", w)
	}
	if !tr.Departure.Equal(trip.Departure) {
		t.Errorf("departure = %v, want instant %v", tr.Departure, trip.Departure)
	}

	if name := tr.Arrival.Location().String(); name != "America/Sao_Paulo" {
		t.Errorf("arrival location = %s, want America/Sao_Paulo", name)
	}
	if w := tr.Arrival.Format("2006-01-02T15:04:05"); w != "2026-12-02T11:00:00" {
		t.Errorf("arrival wall = %s, want 2026-12-02T11:00:00", w)
	}
	if !tr.Arrival.Equal(trip.Arrival) {
		t.Errorf("arrival = %v, want instant %v", tr.Arrival, trip.Arrival)
	}

	assertIDs(t, mustQuery(t, g, "GAR01", D.AddDate(0, 0, 1)))
}

func TestForGarageDate_LocalDateDiffersFromUTCDate(t *testing.T) {
	g := testdb.Pool(t)
	// MAO D 21:00 = D+1 01:00Z: pertence a D.
	late := createTrip(t, g, fixture{id: "MAOD", garage: "GAR01", origin: "MAO", dest: "PVH",
		depLocal: "2026-12-01T21:00:00", arrLocal: "2026-12-02T01:00:00"})
	// MAO D-1 21:00 = D 01:00Z: data UTC é D, mas pertence a D-1.
	prev := createTrip(t, g, fixture{id: "MAOPREV", garage: "GAR01", origin: "MAO", dest: "PVH",
		depLocal: "2026-11-30T21:00:00", arrLocal: "2026-12-01T01:00:00"})
	if late.Departure.UTC().Day() != 2 || prev.Departure.UTC().Day() != 1 {
		t.Fatalf("fixture: departures %v / %v não cruzam o dia em UTC", late.Departure, prev.Departure)
	}

	assertIDs(t, mustQuery(t, g, "GAR01", D), "MAOD")
	assertIDs(t, mustQuery(t, g, "GAR01", D.AddDate(0, 0, 1)))
	assertIDs(t, mustQuery(t, g, "GAR01", D.AddDate(0, 0, -1)), "MAOPREV")
}

func TestForGarageDate_OrdersByInstant(t *testing.T) {
	g := testdb.Pool(t)
	// Inseridas fora de ordem: CBA 19:30 (23:30Z) antes de BSB 20:00 (23:00Z).
	createTrip(t, g, fixture{id: "A_CBA", garage: "GAR01", origin: "CBA", dest: "GYN",
		depLocal: "2026-12-01T19:30:00", arrLocal: "2026-12-02T08:00:00"})
	createTrip(t, g, fixture{id: "B_BSB", garage: "GAR01", origin: "BSB", dest: "GYN",
		depLocal: "2026-12-01T20:00:00", arrLocal: "2026-12-01T23:00:00"})
	createTrip(t, g, fixture{id: "C_EARLY", garage: "GAR01", origin: "FOR", dest: "BSB",
		depLocal: "2026-12-01T06:00:00", arrLocal: "2026-12-01T09:00:00"})

	assertIDs(t, mustQuery(t, g, "GAR01", D), "C_EARLY", "B_BSB", "A_CBA")
}

func TestForGarageDate_TiesByExternalID(t *testing.T) {
	g := testdb.Pool(t)
	// Mesmo instante de partida (BSB e GYN no mesmo fuso), inseridas em ordem inversa.
	createTrip(t, g, fixture{id: "V3", garage: "GAR01", origin: "BSB", dest: "GYN",
		depLocal: "2026-12-01T10:00:00", arrLocal: "2026-12-01T14:00:00"})
	createTrip(t, g, fixture{id: "V1", garage: "GAR01", origin: "GYN", dest: "BSB",
		depLocal: "2026-12-01T10:00:00", arrLocal: "2026-12-01T13:00:00"})
	createTrip(t, g, fixture{id: "V2", garage: "GAR01", origin: "BSB", dest: "FOR",
		depLocal: "2026-12-01T10:00:00", arrLocal: "2026-12-01T13:00:00"})

	assertIDs(t, mustQuery(t, g, "GAR01", D), "V1", "V2", "V3")
}

func TestForGarageDate_StatusAndAllocation(t *testing.T) {
	g := testdb.Pool(t)
	allocated := createTrip(t, g, fixture{id: "ALLOC", garage: "GAR01", origin: "BSB", dest: "GYN",
		depLocal: "2026-12-01T08:00:00", arrLocal: "2026-12-01T12:00:00"})
	allocate(t, g, allocated)
	createTrip(t, g, fixture{id: "FREE", garage: "GAR01", origin: "BSB", dest: "GYN",
		depLocal: "2026-12-01T09:00:00", arrLocal: "2026-12-01T13:00:00"})
	createTrip(t, g, fixture{id: "CANC", garage: "GAR01", origin: "BSB", dest: "GYN",
		depLocal: "2026-12-01T10:00:00", arrLocal: "2026-12-01T14:00:00", status: kernel.StatusCancelled})
	// Alocada e depois cancelada: o cancelamento apaga a alocação.
	later := createTrip(t, g, fixture{id: "ALLOCCANC", garage: "GAR01", origin: "BSB", dest: "GYN",
		depLocal: "2026-12-01T15:00:00", arrLocal: "2026-12-01T19:00:00"})
	allocate(t, g, later)
	testdb.Exec(t, g, `DELETE FROM trip_allocations WHERE trip_id = $1`, later.ID)
	testdb.Exec(t, g, `UPDATE trips SET status = $1 WHERE id = $2`, kernel.StatusCancelled, later.ID)

	got := mustQuery(t, g, "GAR01", D)
	assertIDs(t, got, "ALLOC", "FREE", "CANC", "ALLOCCANC")

	if a := got[0].Allocation; got[0].Status != kernel.StatusScheduled || a == nil ||
		*a != (domain.Allocation{DriverRegistration: "12345", VehiclePrefix: "40512"}) {
		t.Errorf("ALLOC = %+v, allocation %+v", got[0], a)
	}
	if got[1].Status != kernel.StatusScheduled || got[1].Allocation != nil {
		t.Errorf("FREE = %+v, want scheduled without allocation", got[1])
	}
	for _, tr := range got[2:] {
		if tr.Status != kernel.StatusCancelled || tr.Allocation != nil {
			t.Errorf("%s = %+v, want cancelled without allocation", tr.ExternalID, tr)
		}
	}
}

// addTerminalAfterStartup grava o terminal ZZZ (fuso válido) e uma viagem de
// GAR01 em D com origem e destino dados. O chamador monta o Zones antes, como
// a API na subida: ZZZ fica fora dele.
func addTerminalAfterStartup(t *testing.T, g *pgxpool.Pool, origin, destination string) {
	t.Helper()
	testdb.Exec(t, g, `INSERT INTO terminals (code, city, timezone) VALUES ('ZZZ', 'Teste', 'America/Sao_Paulo')`)
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = g.Exec(ctx, `DELETE FROM trips WHERE origin_code = 'ZZZ' OR destination_code = 'ZZZ'`)
		_, _ = g.Exec(ctx, `DELETE FROM terminals WHERE code = 'ZZZ'`)
	})
	dep := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	testdb.InsertTrip(t, g, &testdb.Trip{
		ExternalID: "VZZZ", GarageCode: "GAR01", LineCode: "L1", OriginCode: origin, DestinationCode: destination,
		Departure: dep, Arrival: dep.Add(2 * time.Hour), DepartureLocalDate: D,
		Status: kernel.StatusScheduled, SourceUpdatedAt: sourceUpdatedAt,
	})
}

// Um terminal fora do Zones da subida é erro, nunca um horário no fuso errado.
func TestForGarageDate_TerminalOutsideZones(t *testing.T) {
	for _, tc := range []struct{ name, origin, destination, want string }{
		{"origem", "ZZZ", "BSB", "origin terminal ZZZ"},
		{"destino", "BSB", "ZZZ", "destination terminal ZZZ"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := testdb.Pool(t)
			zones := testdb.Zones(t, g)
			addTerminalAfterStartup(t, g, tc.origin, tc.destination)

			got, err := ForGarageDate(context.Background(), g, zones, "GAR01", D)
			if err == nil || !strings.Contains(err.Error(), tc.want) || errors.Is(err, domain.ErrGarageNotFound) {
				t.Fatalf("err = %v, want erro citando %q", err, tc.want)
			}
			if got != nil {
				t.Errorf("trips = %v, want nil on error", got)
			}
		})
	}
}
