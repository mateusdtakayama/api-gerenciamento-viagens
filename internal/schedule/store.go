// Package schedule é o contexto da escala (ADR 0001): GET
// /garages/{code}/daily-schedule e GET /garages/{code}/export. Só lê: não
// importa os outros contextos.
package schedule

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/kernel"
	"mplan/internal/schedule/domain"
)

// scheduleSQL filtra pela coluna indexada departure_local_date, sem converter
// fuso na leitura. Os fusos vêm do kernel.Zones carregado na subida da API.
const scheduleSQL = `
SELECT t.external_id, t.line_code, t.origin_code, t.destination_code,
       t.departure, t.arrival, t.status,
       a.driver_registration, a.vehicle_prefix
FROM trips t
LEFT JOIN trip_allocations a ON a.trip_id = t.id
WHERE t.garage_code = $1 AND t.departure_local_date = $2::date
ORDER BY t.departure, t.external_id`

// ForGarageDate inclui canceladas e ordena por instante de partida e external_id.
// Cada horário sai no fuso do seu terminal. Um terminal fora de zones é erro,
// nunca um horário no fuso errado.
func ForGarageDate(ctx context.Context, pool *pgxpool.Pool, zones kernel.Zones, garageCode string, date time.Time) ([]domain.Trip, error) {
	var exists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM garages WHERE code = $1)`, garageCode).
		Scan(&exists); err != nil {
		return nil, fmt.Errorf("check garage %s: %w", garageCode, err)
	}
	if !exists {
		return nil, fmt.Errorf("%w: %s", domain.ErrGarageNotFound, garageCode)
	}

	// A data vai como string para o driver não tratá-la como instante no fuso da sessão.
	day := date.Format(time.DateOnly)
	rows, err := pool.Query(ctx, scheduleSQL, garageCode, day)
	if err != nil {
		return nil, fmt.Errorf("query schedule %s %s: %w", garageCode, day, err)
	}
	defer rows.Close()

	trips := []domain.Trip{}
	for rows.Next() {
		var (
			tr              domain.Trip
			driver, vehicle *string
		)
		if err := rows.Scan(&tr.ExternalID, &tr.LineCode, &tr.Origin, &tr.Destination,
			&tr.Departure, &tr.Arrival, &tr.Status, &driver, &vehicle); err != nil {
			return nil, fmt.Errorf("scan schedule %s %s: %w", garageCode, day, err)
		}
		oLoc, ok := zones.Location(tr.Origin)
		if !ok {
			return nil, fmt.Errorf("trip %s: origin terminal %s has no loaded timezone", tr.ExternalID, tr.Origin)
		}
		dLoc, ok := zones.Location(tr.Destination)
		if !ok {
			return nil, fmt.Errorf("trip %s: destination terminal %s has no loaded timezone", tr.ExternalID, tr.Destination)
		}
		tr.Departure = tr.Departure.In(oLoc)
		tr.Arrival = tr.Arrival.In(dLoc)
		// LEFT JOIN: matrícula nula significa viagem sem alocação.
		if driver != nil && vehicle != nil {
			tr.Allocation = &domain.Allocation{DriverRegistration: *driver, VehiclePrefix: *vehicle}
		}
		trips = append(trips, tr)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read schedule %s %s: %w", garageCode, day, err)
	}
	return trips, nil
}
