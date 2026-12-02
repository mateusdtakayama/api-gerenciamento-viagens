package integration_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/dispatch"
	dispatchdomain "mplan/internal/dispatch/domain"
	"mplan/internal/kernel"
	"mplan/internal/legacysync"
	syncdomain "mplan/internal/legacysync/domain"
	"mplan/internal/platform/testdb"
)

const (
	externalID = "V1"
	driver     = "12345"
	vehicle    = "40512"
	minRest    = 8 * time.Hour
	workers    = 10
	rounds     = 5
	// Teto para o teste inteiro: um deadlock entre os locks travaria aqui.
	testTimeout = 30 * time.Second
)

var (
	baseDeparture = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	baseUpdatedAt = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
)

// version monta a versão v da viagem V1, como o sync a gravaria: cada versão
// desloca a partida em v horas e tem updated_at v minutos mais novo.
func version(v int, status kernel.TripStatus) syncdomain.Trip {
	dep := baseDeparture.Add(time.Duration(v) * time.Hour)
	return syncdomain.Trip{
		ExternalID:         externalID,
		GarageCode:         "GAR01",
		LineCode:           "L100",
		OriginCode:         "BSB",
		DestinationCode:    "GYN",
		Departure:          dep,
		Arrival:            dep.Add(3 * time.Hour),
		DepartureLocalDate: time.Date(dep.Year(), dep.Month(), dep.Day(), 0, 0, 0, 0, time.UTC),
		Status:             status,
		SourceUpdatedAt:    baseUpdatedAt.Add(time.Duration(v) * time.Minute),
	}
}

func mustApply(t *testing.T, ctx context.Context, pool *pgxpool.Pool, trip syncdomain.Trip) {
	t.Helper()
	out, err := legacysync.Apply(ctx, pool, trip, minRest)
	if err != nil || len(out.Errs) > 0 {
		t.Fatalf("Apply(%s): out = %+v, err = %v", trip.ExternalID, out, err)
	}
}

func race(fns ...func()) {
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, fn := range fns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			fn()
		}()
	}
	close(start)
	wg.Wait()
}

type tripState struct {
	Status    kernel.TripStatus
	Departure time.Time
}

func loadState(t *testing.T, pool *pgxpool.Pool) (tripState, *testdb.Allocation) {
	t.Helper()
	ctx := context.Background()
	var trip tripState
	if err := pool.QueryRow(ctx, `SELECT status, departure FROM trips WHERE external_id = $1`, externalID).
		Scan(&trip.Status, &trip.Departure); err != nil {
		t.Fatalf("load trip: %v", err)
	}
	var a testdb.Allocation
	err := pool.QueryRow(ctx, `
		SELECT a.trip_id, a.driver_registration, a.vehicle_prefix, a.departure, a.arrival, a.allocated_at
		FROM trip_allocations a JOIN trips t ON t.id = a.trip_id WHERE t.external_id = $1`, externalID).
		Scan(&a.TripID, &a.DriverRegistration, &a.VehiclePrefix, &a.Departure, &a.Arrival, &a.AllocatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return trip, nil
	}
	if err != nil {
		t.Fatalf("load allocation: %v", err)
	}
	return trip, &a
}

// Alocação e sync reagendando a mesma viagem se serializam pelo lock
// da viagem. Ninguém falha por infraestrutura (deadlock, 23P01 vazando), a
// versão mais nova do legado prevalece e uma alocação que sobrou usa o
// intervalo atual da viagem.
func TestAllocateConcurrentWithSyncReschedule(t *testing.T) {
	for round := range rounds {
		pool := testdb.Pool(t)
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		mustApply(t, ctx, pool, version(0, kernel.StatusScheduled))

		var (
			mu   sync.Mutex
			errs []error
		)
		record := func(err error) {
			mu.Lock()
			defer mu.Unlock()
			errs = append(errs, err)
		}
		var fns []func()
		for i := range workers {
			v := i + 1
			fns = append(fns,
				func() {
					_, err := dispatch.Allocate(ctx, pool, externalID, dispatchdomain.Assignment{DriverRegistration: driver, VehiclePrefix: vehicle}, minRest)
					record(err)
				},
				func() {
					out, err := legacysync.Apply(ctx, pool, version(v, kernel.StatusScheduled), minRest)
					if err == nil && len(out.Errs) > 0 {
						err = errors.New(out.Errs[0].Message)
					}
					record(err)
				},
			)
		}
		race(fns...)
		cancel()

		for _, err := range errs {
			if err != nil {
				t.Fatalf("round %d: erro inesperado: %v", round, err)
			}
		}
		trip, alloc := loadState(t, pool)
		if want := version(workers, "").Departure; !trip.Departure.Equal(want) {
			t.Errorf("round %d: departure = %v, want a da versão mais nova %v", round, trip.Departure, want)
		}
		if alloc != nil && !alloc.Departure.Equal(trip.Departure) {
			t.Errorf("round %d: alocação com intervalo desatualizado: %v, viagem %v", round, alloc.Departure, trip.Departure)
		}
	}
}

// O sync reagenda V1 para cima de V2 enquanto um despachante aloca V2 ao
// mesmo motorista de V1. O sync revalida V1 travando motorista → veículo, na
// ordem da alocação, então as duas operações se serializam: ou V1 mantém o
// motorista e a alocação de V2 recebe 409 driver_overlap, ou V2 fica com o
// motorista e o sync libera V1 com o motivo. Nunca os dois, e sem erro de
// infraestrutura (deadlock, 23P01).
func TestSyncRevalidationConcurrentWithAllocation(t *testing.T) {
	for round := range rounds {
		pool := testdb.Pool(t)
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		mustApply(t, ctx, pool, version(0, kernel.StatusScheduled)) // V1: 10:00–13:00
		// V2: 22:00–01:00, a 9h de V1: alocável ao mesmo motorista até o sync
		// mover V1 para cima dela.
		other := version(12, kernel.StatusScheduled)
		other.ExternalID = "V2"
		mustApply(t, ctx, pool, other)
		if _, err := dispatch.Allocate(ctx, pool, externalID, dispatchdomain.Assignment{DriverRegistration: driver, VehiclePrefix: vehicle}, minRest); err != nil {
			t.Fatalf("round %d: alocar V1: %v", round, err)
		}

		var (
			syncOut  legacysync.Outcome
			syncErr  error
			allocErr error
		)
		race(
			func() { syncOut, syncErr = legacysync.Apply(ctx, pool, version(12, kernel.StatusScheduled), minRest) },
			func() {
				_, allocErr = dispatch.Allocate(ctx, pool, "V2", dispatchdomain.Assignment{DriverRegistration: driver, VehiclePrefix: "40513"}, minRest)
			},
		)
		cancel()

		if syncErr != nil || len(syncOut.Errs) > 0 {
			t.Fatalf("round %d: sync = %+v, %v", round, syncOut, syncErr)
		}
		if allocErr != nil && !errors.Is(allocErr, dispatchdomain.ErrDriverOverlap) {
			t.Fatalf("round %d: alocar V2 = %v, want nil ou driver_overlap", round, allocErr)
		}
		v1Kept := !syncOut.AllocationReleased
		v2Allocated := allocErr == nil
		if v1Kept == v2Allocated {
			t.Fatalf("round %d: V1 mantida = %v, V2 alocada = %v; want exatamente uma", round, v1Kept, v2Allocated)
		}
		if !v1Kept && !errors.Is(syncOut.ReleaseReason, dispatchdomain.ErrDriverOverlap) {
			t.Errorf("round %d: motivo = %v, want driver_overlap", round, syncOut.ReleaseReason)
		}
		_, alloc := loadState(t, pool)
		if (alloc != nil) != v1Kept {
			t.Errorf("round %d: alocação de V1 no banco = %+v, want presente = %v", round, alloc, v1Kept)
		}
	}
}

// Alocação disputando com cancelamento (local ou pelo sync) da mesma viagem:
// ao final a viagem está cancelada e nenhuma alocação sobrou; quem chegou
// depois do cancelamento recebe 409 trip_cancelled.
func TestAllocateConcurrentWithCancel(t *testing.T) {
	cancellers := map[string]func(ctx context.Context, pool *pgxpool.Pool) error{
		"cancel local": func(ctx context.Context, pool *pgxpool.Pool) error {
			_, err := dispatch.Cancel(ctx, pool, externalID)
			return err
		},
		"cancel pelo sync": func(ctx context.Context, pool *pgxpool.Pool) error {
			out, err := legacysync.Apply(ctx, pool, version(1, kernel.StatusCancelled), minRest)
			if err == nil && len(out.Errs) > 0 {
				err = errors.New(out.Errs[0].Message)
			}
			return err
		},
	}
	for name, cancelTrip := range cancellers {
		t.Run(name, func(t *testing.T) {
			for round := range rounds {
				pool := testdb.Pool(t)
				ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
				mustApply(t, ctx, pool, version(0, kernel.StatusScheduled))

				allocErrs := make([]error, workers)
				var cancelErr error
				fns := []func(){func() { cancelErr = cancelTrip(ctx, pool) }}
				for i := range workers {
					fns = append(fns, func() {
						_, allocErrs[i] = dispatch.Allocate(ctx, pool, externalID, dispatchdomain.Assignment{DriverRegistration: driver, VehiclePrefix: vehicle}, minRest)
					})
				}
				race(fns...)
				cancel()

				if cancelErr != nil {
					t.Fatalf("round %d: cancelamento falhou: %v", round, cancelErr)
				}
				for i, err := range allocErrs {
					if err != nil && !errors.Is(err, dispatchdomain.ErrTripCancelled) {
						t.Fatalf("round %d: Allocate #%d = %v, want nil ou ErrTripCancelled (409 trip_cancelled)", round, i, err)
					}
				}
				trip, alloc := loadState(t, pool)
				if trip.Status != kernel.StatusCancelled {
					t.Errorf("round %d: status = %s, want cancelled", round, trip.Status)
				}
				if alloc != nil {
					t.Errorf("round %d: viagem cancelada continua alocada a %s/%s", round, alloc.DriverRegistration, alloc.VehiclePrefix)
				}
			}
		})
	}
}
