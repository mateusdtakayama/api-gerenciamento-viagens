package dispatch

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/dispatch/domain"
	"mplan/internal/kernel"
	"mplan/internal/platform/httpx"
	"mplan/internal/platform/testdb"
)

var day = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

const (
	h       = time.Hour
	m       = time.Minute
	minRest = 8 * time.Hour
)

func createTrip(t *testing.T, g *pgxpool.Pool, externalID string, dep, arr time.Time) testdb.Trip {
	t.Helper()
	return createTripFull(t, g, testdb.Trip{
		ExternalID:      externalID,
		OriginCode:      "BSB",
		DestinationCode: "GYN",
		Departure:       dep,
		Arrival:         arr,
		Status:          kernel.StatusScheduled,
	})
}

func createTripFull(t *testing.T, g *pgxpool.Pool, trip testdb.Trip) testdb.Trip {
	t.Helper()
	if trip.GarageCode == "" {
		trip.GarageCode = "GAR01"
	}
	trip.LineCode = "L100"
	trip.Departure = trip.Departure.UTC()
	trip.Arrival = trip.Arrival.UTC()
	trip.DepartureLocalDate = time.Date(trip.Departure.Year(), trip.Departure.Month(), trip.Departure.Day(), 0, 0, 0, 0, time.UTC)
	trip.SourceUpdatedAt = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	testdb.InsertTrip(t, g, &trip)
	return trip
}

func seedAllocation(t *testing.T, g *pgxpool.Pool, trip testdb.Trip, driver, vehicle string) testdb.Allocation {
	t.Helper()
	alloc := testdb.Allocation{
		TripID:             trip.ID,
		DriverRegistration: driver,
		VehiclePrefix:      vehicle,
		Departure:          trip.Departure,
		Arrival:            trip.Arrival,
		AllocatedAt:        time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC),
	}
	testdb.Exec(t, g, `
		INSERT INTO trip_allocations (trip_id, driver_registration, vehicle_prefix, departure, arrival, allocated_at)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		alloc.TripID, alloc.DriverRegistration, alloc.VehiclePrefix, alloc.Departure, alloc.Arrival, alloc.AllocatedAt)
	return alloc
}

func allocationOf(t *testing.T, g *pgxpool.Pool, trip testdb.Trip) *testdb.Allocation {
	t.Helper()
	var a testdb.Allocation
	err := g.QueryRow(context.Background(), `
		SELECT trip_id, driver_registration, vehicle_prefix, departure, arrival, allocated_at
		FROM trip_allocations WHERE trip_id = $1`, trip.ID).
		Scan(&a.TripID, &a.DriverRegistration, &a.VehiclePrefix, &a.Departure, &a.Arrival, &a.AllocatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		t.Fatalf("load allocation of %s: %v", trip.ExternalID, err)
	}
	return &a
}

func req(driver, vehicle string) domain.Assignment {
	return domain.Assignment{DriverRegistration: driver, VehiclePrefix: vehicle}
}

func mustAllocate(t *testing.T, g *pgxpool.Pool, externalID string, r domain.Assignment) AllocateResult {
	t.Helper()
	res, err := Allocate(context.Background(), g, externalID, r, minRest)
	if err != nil {
		t.Fatalf("Allocate(%s, %+v): %v", externalID, r, err)
	}
	return res
}

// assertHTTPError traduz o erro de domínio pela tabela do http.go e confere o
// status e o code que o cliente recebe.
func assertHTTPError(t *testing.T, err error, status int, code, want string) {
	t.Helper()
	err = toHTTP(err)
	var he *httpx.Error
	if !errors.As(err, &he) {
		t.Fatalf("err = %v, want *httpx.Error %d %s", err, status, code)
	}
	if he.Status != status || he.Code != code {
		t.Fatalf("err = %d %s (%s), want %d %s", he.Status, he.Code, he.Message, status, code)
	}
	if want != "" && !strings.Contains(he.Message, want) {
		t.Errorf("Message = %q, deveria citar %s", he.Message, want)
	}
}

func assertAllocation(t *testing.T, got *testdb.Allocation, trip testdb.Trip, driver, vehicle string) {
	t.Helper()
	if got == nil {
		t.Fatalf("allocation of %s: none, want %s/%s", trip.ExternalID, driver, vehicle)
	}
	if got.DriverRegistration != driver || got.VehiclePrefix != vehicle {
		t.Errorf("allocation of %s: %s/%s, want %s/%s", trip.ExternalID, got.DriverRegistration, got.VehiclePrefix, driver, vehicle)
	}
	if !got.Departure.Equal(trip.Departure) || !got.Arrival.Equal(trip.Arrival) {
		t.Errorf("allocation interval: [%v, %v), want [%v, %v)", got.Departure, got.Arrival, trip.Departure, trip.Arrival)
	}
}

func TestAllocate_ScheduledTripWithoutConflict(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTrip(t, g, "V1", day, day.Add(4*h))

	res := mustAllocate(t, g, "V1", req("12345", "40512"))

	want := AllocateResult{ExternalID: "V1", DriverRegistration: "12345", VehiclePrefix: "40512"}
	if res != want {
		t.Errorf("AllocateResult = %+v, want %+v", res, want)
	}
	assertAllocation(t, allocationOf(t, g, trip), trip, "12345", "40512")
}

func TestAllocate_TripNotFound(t *testing.T) {
	g := testdb.Pool(t)

	_, err := Allocate(context.Background(), g, "NAOEXISTE", req("12345", "40512"), minRest)
	assertHTTPError(t, err, http.StatusNotFound, "trip_not_found", "")
}

func TestAllocate_CancelledTrip(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTripFull(t, g, testdb.Trip{
		ExternalID: "V1", OriginCode: "BSB", DestinationCode: "GYN",
		Departure: day, Arrival: day.Add(4 * h), Status: kernel.StatusCancelled,
	})

	_, err := Allocate(context.Background(), g, "V1", req("12345", "40512"), minRest)
	assertHTTPError(t, err, http.StatusConflict, "trip_cancelled", "")
	if a := allocationOf(t, g, trip); a != nil {
		t.Errorf("allocation created for cancelled trip: %+v", *a)
	}
}

func TestAllocate_ReferenceErrors(t *testing.T) {
	tests := []struct {
		name     string
		r        domain.Assignment
		wantCode string
	}{
		{"motorista inexistente", req("99999", "40512"), "unknown_driver"},
		{"veículo inexistente", req("12345", "ZZZ"), "unknown_vehicle"},
		{"motorista de outra garagem", req("34567", "40512"), "driver_garage_mismatch"},
		{"veículo de outra garagem", req("12345", "50601"), "vehicle_garage_mismatch"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := testdb.Pool(t)
			trip := createTrip(t, g, "V1", day, day.Add(4*h))

			_, err := Allocate(context.Background(), g, "V1", tt.r, minRest)
			assertHTTPError(t, err, http.StatusUnprocessableEntity, tt.wantCode, "")
			if a := allocationOf(t, g, trip); a != nil {
				t.Errorf("allocation created: %+v", *a)
			}
		})
	}
}

// Motorista e veículo inválidos aparecem juntos, motorista primeiro; o veículo
// é checado mesmo com o motorista já recusado.
func TestAllocate_ReferenceErrorsBothResources(t *testing.T) {
	tests := []struct {
		name  string
		r     domain.Assignment
		rules []error
	}{
		{"motorista inexistente e veículo de outra garagem", req("99999", "50601"),
			[]error{domain.ErrUnknownDriver, domain.ErrVehicleGarageMismatch}},
		{"motorista de outra garagem e veículo inexistente", req("34567", "ZZZ"),
			[]error{domain.ErrDriverGarageMismatch, domain.ErrUnknownVehicle}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := testdb.Pool(t)
			createTrip(t, g, "V1", day, day.Add(4*h))

			_, err := Allocate(context.Background(), g, "V1", tt.r, minRest)
			var es domain.Errors
			if !errors.As(err, &es) || len(es) != len(tt.rules) {
				t.Fatalf("err = %#v, want domain.Errors com %d itens", err, len(tt.rules))
			}
			fields := []string{"driver_registration", "vehicle_prefix"}
			for i, rule := range tt.rules {
				if !errors.Is(es[i], rule) || es[i].Field != fields[i] {
					t.Errorf("errors[%d] = %+v, want %v em %s", i, *es[i], rule, fields[i])
				}
			}
		})
	}
}

// Um problema de cadastro (422) vem antes de um conflito (409): o pedido não
// chega às consultas de conflito, e a alocação anterior continua.
func TestAllocate_ReferenceErrorBeforeConflict(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTrip(t, g, "V1", day, day.Add(4*h))
	seedAllocation(t, g, trip, "12345", "40513")
	// 40512 está em uma viagem sobreposta: sozinho, daria 409 vehicle_overlap.
	seedAllocation(t, g, createTrip(t, g, "VOVER", day.Add(-1*h), day.Add(1*h)), "23456", "40512")

	_, err := Allocate(context.Background(), g, "V1", req("34567", "40512"), minRest)

	var es domain.Errors
	if !errors.As(err, &es) || len(es) != 1 || !errors.Is(es[0], domain.ErrDriverGarageMismatch) {
		t.Fatalf("err = %#v, want só driver_garage_mismatch", err)
	}
	assertHTTPError(t, err, http.StatusUnprocessableEntity, "driver_garage_mismatch", "34567")
	assertAllocation(t, allocationOf(t, g, trip), trip, "12345", "40513")
}

// Todas as violações saem juntas, na ordem: sobreposição do motorista →
// descanso → sobreposição do veículo.
func TestAllocate_AllViolations(t *testing.T) {
	g := testdb.Pool(t)
	target := createTrip(t, g, "TARGET", day, day.Add(4*h))
	seedAllocation(t, g, createTrip(t, g, "DOVER", day.Add(2*h), day.Add(6*h)), "12345", "40513")
	seedAllocation(t, g, createTrip(t, g, "DREST", day.Add(8*h), day.Add(9*h)), "12345", "A1B2C3")
	seedAllocation(t, g, createTrip(t, g, "VOVER", day.Add(-1*h), day.Add(1*h)), "23456", "40512")

	_, err := Allocate(context.Background(), g, "TARGET", req("12345", "40512"), minRest)

	var es domain.Errors
	if !errors.As(err, &es) {
		t.Fatalf("err = %#v, want domain.Errors", err)
	}
	want := []domain.Conflict{{Rule: domain.ErrDriverOverlap, With: "DOVER"}, {Rule: domain.ErrDriverRest, With: "DREST"}, {Rule: domain.ErrVehicleOverlap, With: "VOVER"}}
	if len(es) != len(want) {
		t.Fatalf("violations = %d, want %d: %v", len(es), len(want), err)
	}
	for i, c := range want {
		if *es[i] != *c.Err() {
			t.Errorf("violations[%d] = %+v, want %+v", i, *es[i], *c.Err())
		}
	}
	assertHTTPError(t, err, http.StatusConflict, "driver_overlap", "DOVER")
	if a := allocationOf(t, g, target); a != nil {
		t.Errorf("allocation created: %+v", *a)
	}
}

func TestAllocate_ConflictsKeepPreviousAllocation(t *testing.T) {
	tests := []struct {
		name               string
		otherDep, otherArr time.Duration // viagem OTHER, relativa a day
		otherDriver        string
		otherVehicle       string
		r                  domain.Assignment
		wantCode           string
	}{
		{"motorista sobreposto", 2 * h, 6 * h, "23456", "40513", req("23456", "40512"), "driver_overlap"},
		{"descanso do motorista menor que 8h", 4*h + 7*h + 59*m, 20 * h, "23456", "40513", req("23456", "40512"), "driver_rest_violation"},
		{"veículo sobreposto", 2 * h, 6 * h, "23456", "40513", req("12345", "40513"), "vehicle_overlap"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := testdb.Pool(t)
			target := createTrip(t, g, "TARGET", day, day.Add(4*h))
			other := createTrip(t, g, "OTHER", day.Add(tt.otherDep), day.Add(tt.otherArr))
			seedAllocation(t, g, target, "12345", "40512")
			seedAllocation(t, g, other, tt.otherDriver, tt.otherVehicle)

			_, err := Allocate(context.Background(), g, "TARGET", tt.r, minRest)
			assertHTTPError(t, err, http.StatusConflict, tt.wantCode, "OTHER")
			assertAllocation(t, allocationOf(t, g, target), target, "12345", "40512")
		})
	}
}

func TestAllocate_ConflictWithoutPreviousAllocation(t *testing.T) {
	g := testdb.Pool(t)
	target := createTrip(t, g, "TARGET", day, day.Add(4*h))
	other := createTrip(t, g, "OTHER", day.Add(-6*h), day.Add(-1*h))
	seedAllocation(t, g, other, "12345", "40513")

	_, err := Allocate(context.Background(), g, "TARGET", req("12345", "40512"), minRest)
	assertHTTPError(t, err, http.StatusConflict, "driver_rest_violation", "OTHER")
	if a := allocationOf(t, g, target); a != nil {
		t.Errorf("allocation created: %+v", *a)
	}
}

func TestAllocate_RestAcrossTimeZones(t *testing.T) {
	cuiaba, err := time.LoadLocation("America/Cuiaba") // UTC-4
	if err != nil {
		t.Fatal(err)
	}
	goiania, err := time.LoadLocation("America/Sao_Paulo") // UTC-3
	if err != nil {
		t.Fatal(err)
	}
	// Parte de CBA às 20:00 locais (00:00Z) e chega em GYN às 06:00 locais (09:00Z).
	firstDep := time.Date(2026, 12, 1, 20, 0, 0, 0, cuiaba)
	firstArr := time.Date(2026, 12, 2, 6, 0, 0, 0, goiania)

	tests := []struct {
		name     string
		nextDep  time.Time // partida de GYN, no horário de Goiânia
		wantCode string
	}{
		{"descanso de exatamente 8h em UTC", time.Date(2026, 12, 2, 14, 0, 0, 0, goiania), ""},
		{"descanso de 7h59 em UTC", time.Date(2026, 12, 2, 13, 59, 0, 0, goiania), "driver_rest_violation"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if rest := tt.nextDep.UTC().Sub(firstArr.UTC()); (rest >= minRest) != (tt.wantCode == "") {
				t.Fatalf("cenário inconsistente: descanso UTC %v", rest)
			}
			g := testdb.Pool(t)
			first := createTripFull(t, g, testdb.Trip{
				ExternalID: "CBAGYN", OriginCode: "CBA", DestinationCode: "GYN",
				Departure: firstDep, Arrival: firstArr, Status: kernel.StatusScheduled,
			})
			next := createTripFull(t, g, testdb.Trip{
				ExternalID: "GYNBSB", OriginCode: "GYN", DestinationCode: "BSB",
				Departure: tt.nextDep, Arrival: tt.nextDep.Add(3 * h), Status: kernel.StatusScheduled,
			})
			seedAllocation(t, g, first, "12345", "40512")

			_, err := Allocate(context.Background(), g, "GYNBSB", req("12345", "40513"), minRest)
			if tt.wantCode == "" {
				if err != nil {
					t.Fatalf("Allocate: %v", err)
				}
				assertAllocation(t, allocationOf(t, g, next), next, "12345", "40513")
				return
			}
			assertHTTPError(t, err, http.StatusConflict, tt.wantCode, "CBAGYN")
		})
	}
}

func TestAllocate_ReplaceVehicleKeepingDriver(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTrip(t, g, "V1", day, day.Add(4*h))
	seedAllocation(t, g, trip, "12345", "40512")

	res := mustAllocate(t, g, "V1", req("12345", "40513"))

	want := AllocateResult{ExternalID: "V1", DriverRegistration: "12345", VehiclePrefix: "40513", Replaced: true}
	if res != want {
		t.Errorf("AllocateResult = %+v, want %+v", res, want)
	}
	assertAllocation(t, allocationOf(t, g, trip), trip, "12345", "40513")
}

func TestAllocate_ReplaceDriverFreesPreviousDriver(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTrip(t, g, "V1", day, day.Add(4*h))
	overlapping := createTrip(t, g, "V2", day.Add(1*h), day.Add(5*h))
	seedAllocation(t, g, trip, "12345", "40512")

	res := mustAllocate(t, g, "V1", req("23456", "40512"))
	if !res.Replaced {
		t.Errorf("Replaced = false, want true")
	}
	assertAllocation(t, allocationOf(t, g, trip), trip, "23456", "40512")

	mustAllocate(t, g, "V2", req("12345", "40513"))
	assertAllocation(t, allocationOf(t, g, overlapping), overlapping, "12345", "40513")
}

func TestAllocate_SamePairIsNoOp(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTrip(t, g, "V1", day, day.Add(4*h))
	before := seedAllocation(t, g, trip, "12345", "40512")

	res := mustAllocate(t, g, "V1", req("12345", "40512"))

	want := AllocateResult{ExternalID: "V1", DriverRegistration: "12345", VehiclePrefix: "40512"}
	if res != want {
		t.Errorf("AllocateResult = %+v, want %+v", res, want)
	}
	after := allocationOf(t, g, trip)
	assertAllocation(t, after, trip, "12345", "40512")
	if !after.AllocatedAt.Equal(before.AllocatedAt) {
		t.Errorf("allocated_at = %v, want %v (inalterado)", after.AllocatedAt, before.AllocatedAt)
	}
}

func TestAllocate_MinRestZeroAllowsAdjacentTrips(t *testing.T) {
	g := testdb.Pool(t)
	prev := createTrip(t, g, "PREV", day.Add(-4*h), day)
	createTrip(t, g, "V1", day, day.Add(4*h))
	seedAllocation(t, g, prev, "12345", "40512")

	if _, err := Allocate(context.Background(), g, "V1", req("12345", "40512"), 0); err != nil {
		t.Fatalf("Allocate com minRest 0: %v", err)
	}
}

func TestMapConstraintError(t *testing.T) {
	other := errors.New("boom")
	tests := []struct {
		name     string
		err      error
		wantCode string // vazio = espera ok == false
	}{
		{"motorista", &pgconn.PgError{Code: "23P01", ConstraintName: "trip_allocations_driver_no_overlap"}, "driver_overlap"},
		{"veículo", &pgconn.PgError{Code: "23P01", ConstraintName: "trip_allocations_vehicle_no_overlap"}, "vehicle_overlap"},
		{"veículo embrulhado", fmt.Errorf("insert: %w", &pgconn.PgError{Code: "23P01", ConstraintName: "trip_allocations_vehicle_no_overlap"}), "vehicle_overlap"},
		{"outra constraint de exclusão", &pgconn.PgError{Code: "23P01", ConstraintName: "outra"}, ""},
		{"outro código", &pgconn.PgError{Code: "23505", ConstraintName: "trip_allocations_driver_no_overlap"}, ""},
		{"erro comum", other, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := mapConstraintError(tt.err)
			if tt.wantCode == "" {
				if ok || got != nil {
					t.Fatalf("mapConstraintError(%v) = %v, %v; want nil, false", tt.err, got, ok)
				}
				return
			}
			if !ok {
				t.Fatalf("mapConstraintError(%v): ok = false, want %s", tt.err, tt.wantCode)
			}
			assertHTTPError(t, got, http.StatusConflict, tt.wantCode, "")
		})
	}
}

func allocateConcurrently(t *testing.T, g *pgxpool.Pool, trips []testdb.Trip, reqFor func(i int) domain.Assignment) []error {
	t.Helper()
	var (
		wg    sync.WaitGroup
		start = make(chan struct{})
		errs  = make([]error, len(trips))
	)
	for i, trip := range trips {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = Allocate(context.Background(), g, trip.ExternalID, reqFor(i), minRest)
		}()
	}
	close(start)
	wg.Wait()
	return errs
}

func assertOneWinner(t *testing.T, errs []error, wantCode string) {
	t.Helper()
	ok := 0
	for i, err := range errs {
		if err == nil {
			ok++
			continue
		}
		var he *httpx.Error
		if !errors.As(toHTTP(err), &he) || he.Status != http.StatusConflict || he.Code != wantCode {
			t.Errorf("goroutine %d: err = %v, want 409 %s", i, err, wantCode)
		}
	}
	if ok != 1 {
		t.Errorf("sucessos = %d, want 1", ok)
	}
}

func countAllocations(t *testing.T, g *pgxpool.Pool, column, value string) int64 {
	t.Helper()
	var n int64
	// column vem só de constantes do próprio teste.
	if err := g.QueryRow(context.Background(), `SELECT count(*) FROM trip_allocations WHERE `+column+` = $1`, value).Scan(&n); err != nil {
		t.Fatalf("count allocations: %v", err)
	}
	return n
}

const concurrentN = 10

func TestAllocate_ConcurrentDriverOverlap(t *testing.T) {
	g := testdb.Pool(t)
	trips := make([]testdb.Trip, concurrentN)
	for i := range trips {
		// Todas contêm o instante day+2h: sobrepostas duas a duas.
		dep := day.Add(time.Duration(i) * 10 * m)
		trips[i] = createTrip(t, g, fmt.Sprintf("C%d", i), dep, dep.Add(3*h))
	}
	vehicles := []string{"40512", "40513", "A1B2C3"}

	errs := allocateConcurrently(t, g, trips, func(i int) domain.Assignment {
		// Veículos repetidos só depois que o motorista já conflitou.
		return req("12345", vehicles[i%len(vehicles)])
	})

	assertOneWinner(t, errs, "driver_overlap")
	if n := countAllocations(t, g, "driver_registration", "12345"); n != 1 {
		t.Errorf("alocações do motorista = %d, want 1", n)
	}
}

func TestAllocate_ConcurrentDriverRest(t *testing.T) {
	g := testdb.Pool(t)
	trips := make([]testdb.Trip, concurrentN)
	for i := range trips {
		// 30min de viagem a cada 45min: nenhuma sobreposição, todas a menos de 8h entre si.
		dep := day.Add(time.Duration(i) * 45 * m)
		trips[i] = createTrip(t, g, fmt.Sprintf("R%d", i), dep, dep.Add(30*m))
	}
	vehicles := []string{"40512", "40513", "A1B2C3"}

	errs := allocateConcurrently(t, g, trips, func(i int) domain.Assignment {
		return req("12345", vehicles[i%len(vehicles)])
	})

	assertOneWinner(t, errs, "driver_rest_violation")
	if n := countAllocations(t, g, "driver_registration", "12345"); n != 1 {
		t.Errorf("alocações do motorista = %d, want 1", n)
	}
}

func TestAllocate_ConcurrentVehicleOverlap(t *testing.T) {
	g := testdb.Pool(t)
	drivers := make([]string, concurrentN)
	for i := range drivers {
		drivers[i] = fmt.Sprintf("9900%04d", i)
		testdb.Exec(t, g, `INSERT INTO drivers (registration, name, garage_code) VALUES ($1, $2, 'GAR01') ON CONFLICT DO NOTHING`,
			drivers[i], "Motorista "+drivers[i])
	}
	trips := make([]testdb.Trip, concurrentN)
	for i := range trips {
		dep := day.Add(time.Duration(i) * 10 * m)
		trips[i] = createTrip(t, g, fmt.Sprintf("W%d", i), dep, dep.Add(3*h))
	}

	errs := allocateConcurrently(t, g, trips, func(i int) domain.Assignment { return req(drivers[i], "40512") })

	assertOneWinner(t, errs, "vehicle_overlap")
	if n := countAllocations(t, g, "vehicle_prefix", "40512"); n != 1 {
		t.Errorf("alocações do veículo = %d, want 1", n)
	}
}

// concurrentN despachantes alocam a mesma viagem, cada um com um par livre.
// O lock da viagem os põe em fila: todos passam, cada um substitui o
// anterior, e sobra uma única alocação, de um dos pares.
func TestAllocate_ConcurrentSameTripDifferentPairs(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTrip(t, g, "V1", day, day.Add(4*h))
	pairs := make([]domain.Assignment, concurrentN)
	for i := range pairs {
		pairs[i] = req(fmt.Sprintf("9800%04d", i), fmt.Sprintf("P%03d", i))
		testdb.Exec(t, g, `INSERT INTO drivers (registration, name, garage_code) VALUES ($1, $2, 'GAR01') ON CONFLICT DO NOTHING`,
			pairs[i].DriverRegistration, "Motorista "+pairs[i].DriverRegistration)
		testdb.Exec(t, g, `INSERT INTO vehicles (prefix, garage_code) VALUES ($1, 'GAR01') ON CONFLICT DO NOTHING`, pairs[i].VehiclePrefix)
	}

	var (
		wg      sync.WaitGroup
		start   = make(chan struct{})
		results = make([]AllocateResult, concurrentN)
		errs    = make([]error, concurrentN)
	)
	for i := range pairs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results[i], errs[i] = Allocate(context.Background(), g, "V1", pairs[i], minRest)
		}()
	}
	close(start)
	wg.Wait()

	fresh := 0
	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d: %v", i, err)
		}
		if !results[i].Replaced {
			fresh++
		}
	}
	// Só o primeiro da fila encontra a viagem sem alocação.
	if fresh != 1 {
		t.Errorf("respostas sem replaced = %d, want 1", fresh)
	}
	got := allocationOf(t, g, trip)
	if got == nil {
		t.Fatal("viagem sem alocação")
	}
	if !slices.Contains(pairs, req(got.DriverRegistration, got.VehiclePrefix)) {
		t.Errorf("alocação final %s/%s não é de nenhum par", got.DriverRegistration, got.VehiclePrefix)
	}
	if n := testdb.CountAllocations(t, g, trip.ID); n != 1 {
		t.Errorf("linhas em trip_allocations da viagem = %d, want 1", n)
	}
}
