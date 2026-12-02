package dispatch

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"mplan/internal/dispatch/domain"
	"mplan/internal/kernel"
)

// Funções SQL do contexto. Todas recebem a transação aberta pelo caso de uso;
// nenhuma decide regra de negócio.

const (
	constraintDriverNoOverlap  = "trip_allocations_driver_no_overlap"
	constraintVehicleNoOverlap = "trip_allocations_vehicle_no_overlap"
	pgExclusionViolation       = "23P01"
)

type lockedTrip struct {
	ID                 int64
	GarageCode         string
	Status             kernel.TripStatus
	Departure, Arrival time.Time
}

// lockTrip trava a viagem (primeiro lock da ordem viagem → motorista → veículo).
func lockTrip(ctx context.Context, tx pgx.Tx, externalID string) (lockedTrip, bool, error) {
	var lt lockedTrip
	err := tx.QueryRow(ctx, `
		SELECT id, garage_code, status, departure, arrival
		FROM trips WHERE external_id = $1 FOR UPDATE`, externalID).
		Scan(&lt.ID, &lt.GarageCode, &lt.Status, &lt.Departure, &lt.Arrival)
	if errors.Is(err, pgx.ErrNoRows) {
		return lockedTrip{}, false, nil
	}
	if err != nil {
		return lockedTrip{}, false, fmt.Errorf("lock trip %s: %w", externalID, err)
	}
	return lt, true, nil
}

type resource struct {
	domain.Resource
	// lockSQL trava a linha e devolve a garagem. NO KEY UPDATE basta para
	// serializar quem disputa o recurso e não bloqueia as checagens de FK
	// (FOR KEY SHARE) de outras tabelas que o referenciam.
	lockSQL      string
	bookingsSQL  string
	constraintID string
}

var (
	driverResource = resource{
		Resource: domain.Driver,
		lockSQL:  `SELECT garage_code FROM drivers WHERE registration = $1 FOR NO KEY UPDATE`,
		bookingsSQL: `
			SELECT t.external_id, a.departure, a.arrival
			FROM trip_allocations a JOIN trips t ON t.id = a.trip_id
			WHERE a.driver_registration = $1 AND a.trip_id <> $2 AND a.departure < $3 AND a.arrival > $4
			ORDER BY a.departure`,
		constraintID: constraintDriverNoOverlap,
	}
	vehicleResource = resource{
		Resource: domain.Vehicle,
		lockSQL:  `SELECT garage_code FROM vehicles WHERE prefix = $1 FOR NO KEY UPDATE`,
		bookingsSQL: `
			SELECT t.external_id, a.departure, a.arrival
			FROM trip_allocations a JOIN trips t ON t.id = a.trip_id
			WHERE a.vehicle_prefix = $1 AND a.trip_id <> $2 AND a.departure < $3 AND a.arrival > $4
			ORDER BY a.departure`,
		constraintID: constraintVehicleNoOverlap,
	}
)

// lockResource trava o motorista ou o veículo e devolve a garagem dele.
func lockResource(ctx context.Context, tx pgx.Tx, r resource, key string) (string, bool, error) {
	var garage string
	err := tx.QueryRow(ctx, r.lockSQL, key).Scan(&garage)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("lock %s %s: %w", r, key, err)
	}
	return garage, true, nil
}

func currentAssignment(ctx context.Context, tx pgx.Tx, tripID int64) (domain.Assignment, bool, error) {
	var a domain.Assignment
	err := tx.QueryRow(ctx, `SELECT driver_registration, vehicle_prefix FROM trip_allocations WHERE trip_id = $1`, tripID).
		Scan(&a.DriverRegistration, &a.VehiclePrefix)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Assignment{}, false, nil
	}
	if err != nil {
		return domain.Assignment{}, false, fmt.Errorf("load allocation of trip %d: %w", tripID, err)
	}
	return a, true, nil
}

// loadBookings carrega as alocações do recurso key em outras viagens cujo
// intervalo, alargado por margin dos dois lados, toca o da viagem.
func loadBookings(ctx context.Context, tx pgx.Tx, r resource, key string, trip lockedTrip, margin time.Duration) ([]domain.Booking, error) {
	rows, err := tx.Query(ctx, r.bookingsSQL, key, trip.ID, trip.Arrival.Add(margin), trip.Departure.Add(-margin))
	if err != nil {
		return nil, fmt.Errorf("load allocations by %s %s: %w", r, key, err)
	}
	bookings, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Booking, error) {
		var b domain.Booking
		err := row.Scan(&b.ExternalID, &b.Departure, &b.Arrival)
		return b, err
	})
	if err != nil {
		return nil, fmt.Errorf("read allocations by %s %s: %w", r, key, err)
	}
	return bookings, nil
}

func insertAllocation(ctx context.Context, tx pgx.Tx, trip lockedTrip, a domain.Assignment) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO trip_allocations (trip_id, driver_registration, vehicle_prefix, departure, arrival)
		VALUES ($1, $2, $3, $4, $5)`,
		trip.ID, a.DriverRegistration, a.VehiclePrefix, trip.Departure, trip.Arrival,
	)
	if err != nil {
		if conflict, ok := mapConstraintError(err); ok {
			return conflict
		}
		return fmt.Errorf("insert allocation of trip %d: %w", trip.ID, err)
	}
	return nil
}

// mapConstraintError traduz o 23P01 da rede de segurança (exclusion
// constraints) no mesmo erro de domínio de conflito.
func mapConstraintError(err error) (error, bool) {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != pgExclusionViolation {
		return nil, false
	}
	for _, r := range []resource{driverResource, vehicleResource} {
		if pgErr.ConstraintName == r.constraintID {
			return domain.ConstraintConflict(r.Resource), true
		}
	}
	return nil, false
}

// markCancelled não toca source_updated_at, para não interferir no
// versionamento do legado.
func markCancelled(ctx context.Context, tx pgx.Tx, tripID int64) error {
	if _, err := tx.Exec(ctx, `UPDATE trips SET status = $1, updated_at = now() WHERE id = $2`,
		kernel.StatusCancelled, tripID); err != nil {
		return fmt.Errorf("cancel trip %d: %w", tripID, err)
	}
	return nil
}
