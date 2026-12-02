package dispatch

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"mplan/internal/dispatch/domain"
	"mplan/internal/kernel"
)

// ReleaseAllocation apaga a alocação da viagem e diz se havia uma. É uma das
// duas funções que dispatch publica para os outros contextos (ADR 0001): o
// legacysync a chama na própria transação, com a viagem já travada, quando o
// legado cancela a viagem. O cancelamento e a troca de alocação daqui usam
// a mesma função, então "liberar a alocação" existe em um só lugar.
//
// Quem chama apaga a alocação antes de mudar o intervalo da viagem: assim o
// ON UPDATE CASCADE da FK composta não tenta mover um intervalo que violaria
// as exclusion constraints.
func ReleaseAllocation(ctx context.Context, tx pgx.Tx, tripID int64) (bool, error) {
	tag, err := tx.Exec(ctx, `DELETE FROM trip_allocations WHERE trip_id = $1`, tripID)
	if err != nil {
		return false, fmt.Errorf("release allocation of trip %d: %w", tripID, err)
	}
	return tag.RowsAffected() > 0, nil
}

// Revalidate decide se a alocação da viagem continua valendo depois que o
// legado muda o horário ou a garagem. É a segunda função que dispatch publica
// (ADR 0001): o legacysync a chama na própria transação, com a viagem já
// travada e antes do UPDATE da viagem.
//
// Trava motorista → veículo (a mesma ordem da alocação) e aplica as mesmas
// regras ao intervalo e à garagem novos: mesma garagem, sem sobreposição e com
// descanso mínimo. Se ainda vale, a alocação fica, e o UPDATE da viagem leva o
// intervalo novo para ela pelo ON UPDATE CASCADE. Se não vale, a alocação é
// apagada e reason diz quais regras falharam (um erro de dispatch/domain; o
// primeiro é o que reason.Error() e ErrorCode mostram).
func Revalidate(ctx context.Context, tx pgx.Tx, tripID int64, externalID string,
	next kernel.Interval, garage string, minRest time.Duration) (released bool, reason error, err error) {
	cur, allocated, err := currentAssignment(ctx, tx, tripID)
	if err != nil || !allocated {
		return false, nil, err
	}
	reason, err = revalidate(ctx, tx, tripID, externalID, cur, next, garage, minRest)
	if err != nil || reason == nil {
		return false, nil, err
	}
	if _, err := ReleaseAllocation(ctx, tx, tripID); err != nil {
		return false, nil, err
	}
	return true, reason, nil
}

// revalidate devolve o motivo da recusa (erro de domínio) ou nil se a
// alocação ainda vale. err é só falha de infraestrutura.
func revalidate(ctx context.Context, tx pgx.Tx, tripID int64, externalID string, a domain.Assignment,
	next kernel.Interval, garage string, minRest time.Duration) (reason error, err error) {
	if err := lockResources(ctx, tx, a, garage); err != nil {
		var de *domain.Error
		if errors.As(err, &de) {
			return err, nil
		}
		return nil, err
	}
	trip := lockedTrip{ID: tripID, GarageCode: garage, Departure: next.Departure, Arrival: next.Arrival}
	driverTrips, err := loadBookings(ctx, tx, driverResource, a.DriverRegistration, trip, minRest)
	if err != nil {
		return nil, err
	}
	vehicleTrips, err := loadBookings(ctx, tx, vehicleResource, a.VehiclePrefix, trip, 0)
	if err != nil {
		return nil, err
	}
	candidate := domain.Booking{ExternalID: externalID, Departure: next.Departure, Arrival: next.Arrival}
	return domain.Violations(domain.Check(candidate, driverTrips, vehicleTrips, minRest)), nil
}
