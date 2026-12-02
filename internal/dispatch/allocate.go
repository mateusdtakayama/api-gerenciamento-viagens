// Package dispatch é o contexto do despacho (ADR 0001): POST
// /trips/{id}/allocate e POST /trips/{id}/cancel. As regras ficam em
// dispatch/domain; aqui ficam os casos de uso, o SQL (store.go), a API
// publicada para outros contextos (release.go) e a borda HTTP (http.go).
package dispatch

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/dispatch/domain"
	"mplan/internal/kernel"
	"mplan/internal/platform/db"
)

// AllocateResult.Replaced indica que havia uma alocação com outro motorista ou
// veículo.
type AllocateResult struct {
	ExternalID, DriverRegistration, VehiclePrefix string
	Replaced                                      bool
}

// Allocate trava viagem → motorista → veículo, nessa ordem, para serializar
// despachantes sem deadlock (ADR 0005). As checagens ignoram a própria viagem,
// para que a alocação anterior seja substituída.
func Allocate(ctx context.Context, pool *pgxpool.Pool, externalID string, a domain.Assignment, minRest time.Duration) (AllocateResult, error) {
	var res AllocateResult
	err := db.WithTx(ctx, pool, func(tx pgx.Tx) error {
		var err error
		res, err = allocate(ctx, tx, externalID, a, minRest)
		return err
	})
	if err != nil {
		return AllocateResult{}, err
	}
	return res, nil
}

func allocate(ctx context.Context, tx pgx.Tx, externalID string, a domain.Assignment, minRest time.Duration) (AllocateResult, error) {
	trip, found, err := lockTrip(ctx, tx, externalID)
	switch {
	case err != nil:
		return AllocateResult{}, err
	case !found:
		return AllocateResult{}, domain.TripNotFound(externalID)
	case trip.Status == kernel.StatusCancelled:
		return AllocateResult{}, domain.TripCancelled(externalID)
	}
	if err := lockResources(ctx, tx, a, trip.GarageCode); err != nil {
		return AllocateResult{}, err
	}

	res := AllocateResult{ExternalID: externalID, DriverRegistration: a.DriverRegistration, VehiclePrefix: a.VehiclePrefix}

	cur, allocated, err := currentAssignment(ctx, tx, trip.ID)
	if err != nil {
		return AllocateResult{}, err
	}
	if allocated && cur == a {
		return res, nil
	}

	driverTrips, err := loadBookings(ctx, tx, driverResource, a.DriverRegistration, trip, minRest)
	if err != nil {
		return AllocateResult{}, err
	}
	vehicleTrips, err := loadBookings(ctx, tx, vehicleResource, a.VehiclePrefix, trip, 0)
	if err != nil {
		return AllocateResult{}, err
	}
	candidate := domain.Booking{ExternalID: externalID, Departure: trip.Departure, Arrival: trip.Arrival}
	if err := domain.Violations(domain.Check(candidate, driverTrips, vehicleTrips, minRest)); err != nil {
		return AllocateResult{}, err
	}

	res.Replaced, err = ReleaseAllocation(ctx, tx, trip.ID)
	if err != nil {
		return AllocateResult{}, err
	}
	if err := insertAllocation(ctx, tx, trip, a); err != nil {
		return AllocateResult{}, err
	}
	return res, nil
}

// lockResources trava motorista → veículo, nessa ordem, e exige que os dois
// existam e sejam da garagem da viagem. O veículo é travado mesmo quando o
// motorista já falhou, para que a resposta liste os dois problemas
// (domain.Errors). Um erro fora do domínio é falha de infraestrutura.
func lockResources(ctx context.Context, tx pgx.Tx, a domain.Assignment, tripGarage string) error {
	driver, err := lockSameGarage(ctx, tx, driverResource, a.DriverRegistration, tripGarage)
	if err != nil {
		return err
	}
	vehicle, err := lockSameGarage(ctx, tx, vehicleResource, a.VehiclePrefix, tripGarage)
	if err != nil {
		return err
	}
	return domain.ResourceErrors(driver, vehicle)
}

// lockSameGarage trava o recurso e devolve o problema dele (inexistente ou de
// outra garagem), ou nil se ele serve; err é só falha de infraestrutura.
func lockSameGarage(ctx context.Context, tx pgx.Tx, r resource, key, tripGarage string) (*domain.Error, error) {
	garage, found, err := lockResource(ctx, tx, r, key)
	switch {
	case err != nil:
		return nil, err
	case !found:
		return domain.UnknownResource(r.Resource, key), nil
	case garage != tripGarage:
		return domain.GarageMismatch(r.Resource, key, garage, tripGarage), nil
	}
	return nil, nil
}
