package testdb

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/kernel"
	"mplan/internal/platform/db"
)

// Trip espelha uma linha de trips, para preparar e conferir o banco nos testes.
// Instantes em UTC; DepartureLocalDate é a data da partida no fuso da origem.
type Trip struct {
	ID                 int64
	ExternalID         string
	GarageCode         string
	LineCode           string
	OriginCode         string
	DestinationCode    string
	Departure          time.Time
	Arrival            time.Time
	DepartureLocalDate time.Time
	Status             kernel.TripStatus
	SourceUpdatedAt    time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// Allocation espelha uma linha de trip_allocations. Departure e Arrival
// acompanham a viagem pela FK composta com ON UPDATE CASCADE.
type Allocation struct {
	TripID             int64
	DriverRegistration string
	VehiclePrefix      string
	Departure          time.Time
	Arrival            time.Time
	AllocatedAt        time.Time
}

// Exec roda um comando de preparação e falha o teste se der erro.
func Exec(t testing.TB, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("testdb: exec %q: %v", sql, err)
	}
}

// InsertTrip grava a viagem como o sync gravaria e preenche trip.ID.
func InsertTrip(t testing.TB, pool *pgxpool.Pool, trip *Trip) {
	t.Helper()
	err := pool.QueryRow(context.Background(), `
		INSERT INTO trips (external_id, garage_code, line_code, origin_code, destination_code,
			departure, arrival, departure_local_date, status, source_updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING id`,
		trip.ExternalID, trip.GarageCode, trip.LineCode, trip.OriginCode, trip.DestinationCode,
		trip.Departure, trip.Arrival, trip.DepartureLocalDate, trip.Status, trip.SourceUpdatedAt,
	).Scan(&trip.ID)
	if err != nil {
		t.Fatalf("testdb: insert trip %s: %v", trip.ExternalID, err)
	}
}

// InsertAllocation grava a alocação com o intervalo da própria viagem.
func InsertAllocation(t testing.TB, pool *pgxpool.Pool, trip Trip, driver, vehicle string) {
	t.Helper()
	Exec(t, pool, `
		INSERT INTO trip_allocations (trip_id, driver_registration, vehicle_prefix, departure, arrival)
		VALUES ($1, $2, $3, $4, $5)`,
		trip.ID, driver, vehicle, trip.Departure, trip.Arrival)
}

// Zones monta o kernel.Zones dos terminais gravados agora, como a API faz na
// subida.
func Zones(t testing.TB, pool *pgxpool.Pool) kernel.Zones {
	t.Helper()
	tzByCode, err := db.TerminalZones(context.Background(), pool)
	if err != nil {
		t.Fatalf("testdb: %v", err)
	}
	z, err := kernel.NewZones(tzByCode)
	if err != nil {
		t.Fatalf("testdb: %v", err)
	}
	return z
}

// TerminalLocation carrega o fuso do terminal gravado no seed.
func TerminalLocation(t testing.TB, pool *pgxpool.Pool, code string) *time.Location {
	t.Helper()
	var tz string
	if err := pool.QueryRow(context.Background(), `SELECT timezone FROM terminals WHERE code = $1`, code).Scan(&tz); err != nil {
		t.Fatalf("testdb: timezone of %s: %v", code, err)
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		t.Fatalf("testdb: load %s: %v", tz, err)
	}
	return loc
}

// LoadTrip lê a linha inteira da viagem; ok = false quando ela não existe.
func LoadTrip(t testing.TB, pool *pgxpool.Pool, externalID string) (Trip, bool) {
	t.Helper()
	var tr Trip
	err := pool.QueryRow(context.Background(), `
		SELECT id, external_id, garage_code, line_code, origin_code, destination_code,
			departure, arrival, departure_local_date, status, source_updated_at, created_at, updated_at
		FROM trips WHERE external_id = $1`, externalID).Scan(
		&tr.ID, &tr.ExternalID, &tr.GarageCode, &tr.LineCode, &tr.OriginCode, &tr.DestinationCode,
		&tr.Departure, &tr.Arrival, &tr.DepartureLocalDate, &tr.Status, &tr.SourceUpdatedAt, &tr.CreatedAt, &tr.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Trip{}, false
	}
	if err != nil {
		t.Fatalf("testdb: load trip %s: %v", externalID, err)
	}
	return tr, true
}

// CountAllocations conta as alocações da viagem (0 ou 1).
func CountAllocations(t testing.TB, pool *pgxpool.Pool, tripID int64) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM trip_allocations WHERE trip_id = $1`, tripID).Scan(&n); err != nil {
		t.Fatalf("testdb: count allocations: %v", err)
	}
	return n
}
