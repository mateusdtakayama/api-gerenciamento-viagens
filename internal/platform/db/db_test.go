package db_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/platform/db"
	"mplan/internal/platform/testdb"
)

// fixtures cria o mínimo de cadastro para os testes de constraint,
// com códigos próprios para não depender do seed (T5).
func fixtures(t *testing.T, g *pgxpool.Pool) {
	t.Helper()
	stmts := []string{
		`INSERT INTO garages (code, name) VALUES ('TST01', 'Garagem Teste') ON CONFLICT DO NOTHING`,
		`INSERT INTO terminals (code, city, timezone) VALUES ('TAA', 'A', 'America/Sao_Paulo'), ('TBB', 'B', 'America/Manaus') ON CONFLICT DO NOTHING`,
		`INSERT INTO drivers (registration, name, garage_code) VALUES ('90000001', 'Motorista A', 'TST01') ON CONFLICT DO NOTHING`,
		`INSERT INTO vehicles (prefix, garage_code) VALUES ('T0001', 'TST01'), ('T0002', 'TST01') ON CONFLICT DO NOTHING`,
	}
	for _, s := range stmts {
		mustExec(t, g, s)
	}
}

func mustExec(t *testing.T, g *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := g.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

func insertTrip(g *pgxpool.Pool, externalID string, dep, arr time.Time) (int64, error) {
	var id int64
	err := g.QueryRow(context.Background(), `
		INSERT INTO trips (external_id, garage_code, line_code, origin_code, destination_code,
		                   departure, arrival, departure_local_date, status, source_updated_at)
		VALUES ($1, 'TST01', 'L1', 'TAA', 'TBB', $2, $3, $4::date, 'scheduled', now())
		RETURNING id`, externalID, dep, arr, dep.Format(time.DateOnly)).Scan(&id)
	return id, err
}

func allocate(g *pgxpool.Pool, tripID int64, driver, vehicle string, dep, arr time.Time) error {
	_, err := g.Exec(context.Background(), `
		INSERT INTO trip_allocations (trip_id, driver_registration, vehicle_prefix, departure, arrival)
		VALUES ($1, $2, $3, $4, $5)`, tripID, driver, vehicle, dep, arr)
	return err
}

func at(h int) time.Time { return time.Date(2026, 12, 1, h, 0, 0, 0, time.UTC) }

func TestMigrateIsIdempotent(t *testing.T) {
	g := testdb.Pool(t) // já migrado uma vez

	if err := db.Migrate(context.Background(), g); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
}

func TestTripExternalIDIsUnique(t *testing.T) {
	g := testdb.Pool(t)
	fixtures(t, g)

	if _, err := insertTrip(g, "V1", at(8), at(10)); err != nil {
		t.Fatalf("first insert: %v", err)
	}
	_, err := insertTrip(g, "V1", at(12), at(14))
	assertViolation(t, err, "trips_external_id_key")
}

func TestAllocationRejectsDriverOverlap(t *testing.T) {
	g := testdb.Pool(t)
	fixtures(t, g)
	t1, _ := insertTrip(g, "V1", at(8), at(12))
	t2, _ := insertTrip(g, "V2", at(11), at(14))

	if err := allocate(g, t1, "90000001", "T0001", at(8), at(12)); err != nil {
		t.Fatalf("first allocation: %v", err)
	}
	err := allocate(g, t2, "90000001", "T0002", at(11), at(14))
	assertViolation(t, err, "trip_allocations_driver_no_overlap")
}

func TestAllocationRejectsVehicleOverlap(t *testing.T) {
	g := testdb.Pool(t)
	fixtures(t, g)
	mustExec(t, g, `INSERT INTO drivers (registration, name, garage_code) VALUES ('90000002', 'Motorista B', 'TST01') ON CONFLICT DO NOTHING`)
	t1, _ := insertTrip(g, "V1", at(8), at(12))
	t2, _ := insertTrip(g, "V2", at(11), at(14))

	if err := allocate(g, t1, "90000001", "T0001", at(8), at(12)); err != nil {
		t.Fatalf("first allocation: %v", err)
	}
	err := allocate(g, t2, "90000002", "T0001", at(11), at(14))
	assertViolation(t, err, "trip_allocations_vehicle_no_overlap")
}

func TestAllocationAcceptsTouchingIntervals(t *testing.T) {
	g := testdb.Pool(t)
	fixtures(t, g)
	t1, _ := insertTrip(g, "V1", at(8), at(12))
	t2, _ := insertTrip(g, "V2", at(12), at(14))

	if err := allocate(g, t1, "90000001", "T0001", at(8), at(12)); err != nil {
		t.Fatalf("first allocation: %v", err)
	}
	if err := allocate(g, t2, "90000001", "T0001", at(12), at(14)); err != nil {
		t.Fatalf("touching interval must be accepted: %v", err)
	}
}

func TestAllocationIntervalFollowsTripTimes(t *testing.T) {
	g := testdb.Pool(t)
	fixtures(t, g)
	t1, _ := insertTrip(g, "V1", at(8), at(12))
	if err := allocate(g, t1, "90000001", "T0001", at(8), at(12)); err != nil {
		t.Fatalf("allocation: %v", err)
	}

	mustExec(t, g, `UPDATE trips SET departure = $1, arrival = $2 WHERE id = $3`, at(9), at(13), t1)

	var dep time.Time
	if err := g.QueryRow(context.Background(), `SELECT departure FROM trip_allocations WHERE trip_id = $1`, t1).Scan(&dep); err != nil {
		t.Fatal(err)
	}
	if !dep.Equal(at(9)) {
		t.Fatalf("allocation departure = %v, want cascaded %v", dep, at(9))
	}
}

func TestTerminalConstraints(t *testing.T) {
	g := testdb.Pool(t)
	tests := []struct {
		name, code, tz string
	}{
		{"unknown timezone", "TCC", "America/Atlantis"},
		{"lowercase code", "tcc", "America/Sao_Paulo"},
		{"code too long", "TCCC", "America/Sao_Paulo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := g.Exec(context.Background(), `INSERT INTO terminals (code, city, timezone) VALUES ($1, 'X', $2)`, tt.code, tt.tz)
			if err == nil {
				_, _ = g.Exec(context.Background(), `DELETE FROM terminals WHERE code = $1`, tt.code)
				t.Fatal("want rejection, got nil")
			}
		})
	}
}

func assertViolation(t *testing.T, err error, constraint string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), constraint) {
		t.Fatalf("want violation of %s, got %v", constraint, err)
	}
}
