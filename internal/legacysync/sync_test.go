package legacysync

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/dispatch"
	"mplan/internal/kernel"
	"mplan/internal/legacysync/domain"
	"mplan/internal/platform/testdb"
)

// storeTrip é a viagem do enunciado já resolvida (CBA 20:00 → GYN 11:00),
// com o updated_at informado.
func storeTrip(externalID string, updatedAt time.Time) domain.Trip {
	return domain.Trip{
		ExternalID:         externalID,
		GarageCode:         "GAR01",
		LineCode:           "L100",
		OriginCode:         "CBA",
		DestinationCode:    "GYN",
		Departure:          time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC),
		Arrival:            time.Date(2026, 3, 10, 14, 0, 0, 0, time.UTC),
		DepartureLocalDate: time.Date(2026, 3, 9, 0, 0, 0, 0, time.UTC),
		Status:             kernel.StatusScheduled,
		SourceUpdatedAt:    updatedAt.UTC(),
	}
}

// minRest é o DRIVER_MIN_REST padrão, o mesmo da alocação.
const minRest = 8 * time.Hour

var baseUpdatedAt = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func mustApply(t *testing.T, g *pgxpool.Pool, trip domain.Trip) Outcome {
	t.Helper()
	out, err := Apply(context.Background(), g, trip, minRest)
	if err != nil {
		t.Fatalf("Apply(%s): %v", trip.ExternalID, err)
	}
	return out
}

// countTripRows conta as linhas do external_id: prova que nada foi duplicado.
func countTripRows(t *testing.T, g *pgxpool.Pool, externalID string) int {
	t.Helper()
	var n int
	if err := g.QueryRow(context.Background(), `SELECT count(*) FROM trips WHERE external_id = $1`, externalID).Scan(&n); err != nil {
		t.Fatalf("count trips: %v", err)
	}
	return n
}

func loadTrip(t *testing.T, g *pgxpool.Pool, externalID string) testdb.Trip {
	t.Helper()
	if n := countTripRows(t, g, externalID); n != 1 {
		t.Fatalf("want 1 row for %s, got %d", externalID, n)
	}
	trip, _ := testdb.LoadTrip(t, g, externalID)
	return trip
}

// assertSameContent compara os campos de negócio (ignora ID e timestamps da linha).
func assertSameContent(t *testing.T, got testdb.Trip, want domain.Trip) {
	t.Helper()
	if got.ExternalID != want.ExternalID || got.GarageCode != want.GarageCode ||
		got.LineCode != want.LineCode || got.OriginCode != want.OriginCode ||
		got.DestinationCode != want.DestinationCode || got.Status != want.Status {
		t.Errorf("text fields: got %+v, want %+v", got, want)
	}
	times := []struct {
		name      string
		got, want time.Time
	}{
		{"departure", got.Departure, want.Departure},
		{"arrival", got.Arrival, want.Arrival},
		{"departure_local_date", got.DepartureLocalDate, want.DepartureLocalDate},
		{"source_updated_at", got.SourceUpdatedAt, want.SourceUpdatedAt},
	}
	for _, tt := range times {
		if !tt.got.Equal(tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, tt.got, tt.want)
		}
	}
}

// loadReferences usa o Zones recebido (o da subida) e lê as garagens.
func TestLoadReferences_Seed(t *testing.T) {
	g := testdb.Pool(t)
	zones := testdb.Zones(t, g)

	refs, err := loadReferences(context.Background(), g, zones)
	if err != nil {
		t.Fatalf("loadReferences: %v", err)
	}
	if loc, ok := refs.Zones.Location("CBA"); !ok || loc.String() != "America/Cuiaba" {
		t.Errorf("Zones.Location(CBA) = %v, %v; want America/Cuiaba", loc, ok)
	}
	if len(refs.Garages) != 2 || !refs.Garages["GAR01"] || !refs.Garages["GAR02"] {
		t.Errorf("garages: got %v, want GAR01 and GAR02", refs.Garages)
	}
}

func TestApply_NewTripCreated(t *testing.T) {
	g := testdb.Pool(t)
	trip := storeTrip("V0001", baseUpdatedAt)

	out := mustApply(t, g, trip)

	if out.Status != StatusCreated || len(out.Errs) > 0 || out.AllocationReleased {
		t.Fatalf("outcome: got %+v, want created", out)
	}
	got := loadTrip(t, g, "V0001")
	assertSameContent(t, got, trip)
	if got.ID == 0 {
		t.Error("id not assigned")
	}
}

func TestApply_FirstVersionCancelledCreated(t *testing.T) {
	g := testdb.Pool(t)
	trip := storeTrip("V0002", baseUpdatedAt)
	trip.Status = kernel.StatusCancelled

	out := mustApply(t, g, trip)

	if out.Status != StatusCreated {
		t.Fatalf("status: got %q, want created", out.Status)
	}
	if got := loadTrip(t, g, "V0002"); got.Status != kernel.StatusCancelled {
		t.Errorf("stored status: got %q, want cancelled", got.Status)
	}
}

func TestApply_NewerVersionUpdated(t *testing.T) {
	g := testdb.Pool(t)
	mustApply(t, g, storeTrip("V0003", baseUpdatedAt))

	newer := storeTrip("V0003", baseUpdatedAt.Add(time.Minute))
	newer.GarageCode = "GAR02"
	newer.LineCode = "L200"
	newer.OriginCode = "BSB"
	newer.DestinationCode = "MAO"
	newer.Departure = time.Date(2026, 3, 11, 13, 0, 0, 0, time.UTC)
	newer.Arrival = time.Date(2026, 3, 11, 20, 0, 0, 0, time.UTC)
	newer.DepartureLocalDate = time.Date(2026, 3, 11, 0, 0, 0, 0, time.UTC)
	newer.Status = kernel.StatusCancelled

	out := mustApply(t, g, newer)

	if out.Status != StatusUpdated || len(out.Errs) > 0 {
		t.Fatalf("outcome: got %+v, want updated", out)
	}
	assertSameContent(t, loadTrip(t, g, "V0003"), newer)
}

// Mesmo updated_at é a mesma versão (unchanged), mesmo com conteúdo
// diferente; mais antigo é ignored_stale. Nos dois casos, nada é gravado.
func TestApply_StaleVersionsIgnored(t *testing.T) {
	cases := []struct {
		name       string
		updatedAt  time.Time
		wantStatus string
	}{
		{"equal updated_at", baseUpdatedAt, StatusUnchanged},
		{"older updated_at", baseUpdatedAt.Add(-time.Second), StatusIgnoredStale},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := testdb.Pool(t)
			stored := storeTrip("V0004", baseUpdatedAt)
			mustApply(t, g, stored)
			before := loadTrip(t, g, "V0004")

			stale := storeTrip("V0004", tc.updatedAt)
			stale.LineCode = "L999"
			stale.GarageCode = "GAR02"
			stale.Status = kernel.StatusCancelled
			out := mustApply(t, g, stale)

			if out.Status != tc.wantStatus || len(out.Errs) > 0 {
				t.Fatalf("outcome: got %+v, want %s", out, tc.wantStatus)
			}
			after := loadTrip(t, g, "V0004")
			assertSameContent(t, after, stored)
			if !after.UpdatedAt.Equal(before.UpdatedAt) {
				t.Errorf("row updated_at changed: %v → %v", before.UpdatedAt, after.UpdatedAt)
			}
		})
	}
}

func TestApply_ReapplySameTripUnchanged(t *testing.T) {
	g := testdb.Pool(t)
	trip := storeTrip("V0005", baseUpdatedAt)
	if out := mustApply(t, g, trip); out.Status != StatusCreated {
		t.Fatalf("first apply: got %q, want created", out.Status)
	}

	out := mustApply(t, g, trip)

	if out.Status != StatusUnchanged {
		t.Fatalf("second apply: got %q, want unchanged", out.Status)
	}
	if n := countTripRows(t, g, "V0005"); n != 1 {
		t.Errorf("rows: got %d, want 1", n)
	}
}

func TestApply_ConcurrentVersionsMaxUpdatedAtWins(t *testing.T) {
	g := testdb.Pool(t)
	const n = 10

	versions := make([]domain.Trip, n)
	for i := range versions {
		v := storeTrip("V0006", baseUpdatedAt.Add(time.Duration(i)*time.Minute))
		v.LineCode = fmt.Sprintf("L%d", i)
		versions[i] = v
	}
	latest := versions[n-1]
	rand.Shuffle(n, func(i, j int) { versions[i], versions[j] = versions[j], versions[i] })

	var (
		wg       sync.WaitGroup
		start    = make(chan struct{})
		outcomes = make([]Outcome, n)
		errs     = make([]error, n)
	)
	for i, v := range versions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			outcomes[i], errs[i] = Apply(context.Background(), g, v, minRest)
		}()
	}
	close(start)
	wg.Wait()

	created := 0
	for i := range n {
		if errs[i] != nil {
			t.Errorf("Apply %d: %v", i, errs[i])
		}
		if outcomes[i].Status == StatusCreated {
			created++
		}
	}
	if created != 1 {
		t.Errorf("created outcomes: got %d, want 1", created)
	}
	assertSameContent(t, loadTrip(t, g, "V0006"), latest)
}

func TestApply_CancelledContextReturnsError(t *testing.T) {
	g := testdb.Pool(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := Apply(ctx, g, storeTrip("V0007", baseUpdatedAt), minRest); err == nil {
		t.Fatal("want error for cancelled context, got nil")
	}
	if n := countTripRows(t, g, "V0007"); n != 0 {
		t.Errorf("rows: got %d, want 0", n)
	}
}

func allocate(t *testing.T, g *pgxpool.Pool, externalID, driver, vehicle string) testdb.Allocation {
	t.Helper()
	trip := loadTrip(t, g, externalID)
	testdb.InsertAllocation(t, g, trip, driver, vehicle)
	return testdb.Allocation{
		TripID:             trip.ID,
		DriverRegistration: driver,
		VehiclePrefix:      vehicle,
		Departure:          trip.Departure,
		Arrival:            trip.Arrival,
	}
}

func loadAllocations(t *testing.T, g *pgxpool.Pool, externalID string) []testdb.Allocation {
	t.Helper()
	trip := loadTrip(t, g, externalID)
	rows, err := g.Query(context.Background(), `
		SELECT trip_id, driver_registration, vehicle_prefix, departure, arrival, allocated_at
		FROM trip_allocations WHERE trip_id = $1`, trip.ID)
	if err != nil {
		t.Fatalf("load allocations: %v", err)
	}
	allocs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (testdb.Allocation, error) {
		var a testdb.Allocation
		err := row.Scan(&a.TripID, &a.DriverRegistration, &a.VehiclePrefix, &a.Departure, &a.Arrival, &a.AllocatedAt)
		return a, err
	})
	if err != nil {
		t.Fatalf("read allocations: %v", err)
	}
	return allocs
}

func TestApply_CancelAllocatedTripReleasesAllocation(t *testing.T) {
	g := testdb.Pool(t)
	mustApply(t, g, storeTrip("V0101", baseUpdatedAt))
	allocate(t, g, "V0101", "12345", "40512")

	newer := storeTrip("V0101", baseUpdatedAt.Add(time.Minute))
	newer.Status = kernel.StatusCancelled
	out := mustApply(t, g, newer)

	if out.Status != StatusUpdated || len(out.Errs) > 0 || !out.AllocationReleased {
		t.Fatalf("outcome: got %+v, want updated with allocation released", out)
	}
	if !errors.Is(out.ReleaseReason, domain.ErrReleasedByCancellation) {
		t.Errorf("release reason: got %v, want ErrReleasedByCancellation", out.ReleaseReason)
	}
	assertSameContent(t, loadTrip(t, g, "V0101"), newer)
	if n := len(loadAllocations(t, g, "V0101")); n != 0 {
		t.Errorf("allocations: got %d, want 0", n)
	}
}

func TestApply_CancelTripWithoutAllocation(t *testing.T) {
	g := testdb.Pool(t)
	mustApply(t, g, storeTrip("V0102", baseUpdatedAt))

	newer := storeTrip("V0102", baseUpdatedAt.Add(time.Minute))
	newer.Status = kernel.StatusCancelled
	out := mustApply(t, g, newer)

	if out.Status != StatusUpdated || len(out.Errs) > 0 || out.AllocationReleased {
		t.Fatalf("outcome: got %+v, want updated without release", out)
	}
	assertSameContent(t, loadTrip(t, g, "V0102"), newer)
}

// O legado é a fonte da verdade: uma versão mais nova com scheduled reativa a
// viagem cancelada, com os dados novos e sem alocação.
func TestApply_NewerScheduledReactivatesCancelledTrip(t *testing.T) {
	g := testdb.Pool(t)
	stored := storeTrip("V0103", baseUpdatedAt)
	stored.Status = kernel.StatusCancelled
	mustApply(t, g, stored)

	newer := storeTrip("V0103", baseUpdatedAt.Add(time.Minute))
	newer.LineCode = "L200"
	newer.Departure = newer.Departure.Add(time.Hour)
	out := mustApply(t, g, newer)

	if out.Status != StatusUpdated || !out.Reactivated || len(out.Errs) > 0 || out.AllocationReleased {
		t.Fatalf("outcome: got %+v, want updated and reactivated", out)
	}
	assertSameContent(t, loadTrip(t, g, "V0103"), newer)
	if n := len(loadAllocations(t, g, "V0103")); n != 0 {
		t.Errorf("allocations: got %d, want 0", n)
	}
}

// Uma scheduled mais antiga não reativa.
func TestApply_OlderScheduledDoesNotReactivate(t *testing.T) {
	g := testdb.Pool(t)
	stored := storeTrip("V0109", baseUpdatedAt)
	stored.Status = kernel.StatusCancelled
	mustApply(t, g, stored)

	older := storeTrip("V0109", baseUpdatedAt.Add(-time.Minute))
	out := mustApply(t, g, older)

	if out.Status != StatusIgnoredStale || out.Reactivated {
		t.Fatalf("outcome: got %+v, want ignored_stale", out)
	}
	if got := loadTrip(t, g, "V0109"); got.Status != kernel.StatusCancelled {
		t.Errorf("status: got %s, want cancelled", got.Status)
	}
}

// O legado vence também quando o cancelamento veio da API do despachante.
func TestApply_ReactivatesTripCancelledByDispatcher(t *testing.T) {
	g := testdb.Pool(t)
	mustApply(t, g, storeTrip("V0110", baseUpdatedAt))
	allocate(t, g, "V0110", "12345", "40512")
	if _, err := dispatch.Cancel(context.Background(), g, "V0110"); err != nil {
		t.Fatalf("dispatch.Cancel: %v", err)
	}

	newer := storeTrip("V0110", baseUpdatedAt.Add(time.Minute))
	out := mustApply(t, g, newer)

	if out.Status != StatusUpdated || !out.Reactivated {
		t.Fatalf("outcome: got %+v, want updated and reactivated", out)
	}
	if got := loadTrip(t, g, "V0110"); got.Status != kernel.StatusScheduled {
		t.Errorf("status: got %s, want scheduled", got.Status)
	}
	if n := len(loadAllocations(t, g, "V0110")); n != 0 {
		t.Errorf("allocations: got %d, want 0 (volta pendente)", n)
	}
}

func TestApply_CancelledTripNewerCancelledUpdated(t *testing.T) {
	g := testdb.Pool(t)
	stored := storeTrip("V0104", baseUpdatedAt)
	stored.Status = kernel.StatusCancelled
	mustApply(t, g, stored)

	newer := storeTrip("V0104", baseUpdatedAt.Add(time.Minute))
	newer.Status = kernel.StatusCancelled
	newer.LineCode = "L200"
	out := mustApply(t, g, newer)

	if out.Status != StatusUpdated || len(out.Errs) > 0 || out.Reactivated {
		t.Fatalf("outcome: got %+v, want updated without reactivated", out)
	}
	assertSameContent(t, loadTrip(t, g, "V0104"), newer)
}

// Um reagendamento revalida a alocação com as regras da alocação: se o
// motorista e o veículo ainda servem, ela fica e acompanha o intervalo novo;
// se a garagem muda, eles deixam de servir e a alocação é liberada com motivo.
func TestApply_ScheduleChangeRevalidatesAllocation(t *testing.T) {
	cases := []struct {
		name         string
		change       func(*domain.Trip)
		wantReleased bool
		wantReason   string
	}{
		{"departure", func(tr *domain.Trip) { tr.Departure = tr.Departure.Add(30 * time.Minute) }, false, ""},
		{"arrival", func(tr *domain.Trip) { tr.Arrival = tr.Arrival.Add(30 * time.Minute) }, false, ""},
		{"garage_code", func(tr *domain.Trip) { tr.GarageCode = "GAR02" }, true, "driver_garage_mismatch"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := testdb.Pool(t)
			mustApply(t, g, storeTrip("V0105", baseUpdatedAt))
			allocate(t, g, "V0105", "12345", "40512")

			newer := storeTrip("V0105", baseUpdatedAt.Add(time.Minute))
			tc.change(&newer)
			out := mustApply(t, g, newer)

			if out.Status != StatusUpdated || len(out.Errs) > 0 || out.AllocationReleased != tc.wantReleased {
				t.Fatalf("outcome: got %+v, want updated, released = %v", out, tc.wantReleased)
			}
			assertSameContent(t, loadTrip(t, g, "V0105"), newer)
			allocs := loadAllocations(t, g, "V0105")
			if tc.wantReleased {
				if code, _ := dispatch.ErrorCode(out.ReleaseReason); code != tc.wantReason {
					t.Errorf("release reason: got %v (%s), want %s", out.ReleaseReason, code, tc.wantReason)
				}
				if len(allocs) != 0 {
					t.Errorf("allocations: got %d, want 0", len(allocs))
				}
				return
			}
			if out.ReleaseReason != nil {
				t.Errorf("release reason: got %v, want nil", out.ReleaseReason)
			}
			// A alocação mantida acompanha o intervalo novo (ON UPDATE CASCADE).
			if len(allocs) != 1 || !allocs[0].Departure.Equal(newer.Departure) || !allocs[0].Arrival.Equal(newer.Arrival) {
				t.Errorf("allocation: got %+v, want kept with %v–%v", allocs, newer.Departure, newer.Arrival)
			}
		})
	}
}

// O reagendamento que faz o motorista sobrepor outra viagem dele libera a
// alocação desta viagem, com o motivo, e não mexe na outra.
func TestApply_RescheduleOverlappingOtherAllocationReleasesWithoutConflict(t *testing.T) {
	g := testdb.Pool(t)
	// A: 00:00–14:00 UTC; B: 16:00–20:00 UTC, mesmo motorista, sem sobreposição.
	mustApply(t, g, storeTrip("V0106", baseUpdatedAt))
	tripB := storeTrip("V0107", baseUpdatedAt)
	tripB.Departure = time.Date(2026, 3, 10, 16, 0, 0, 0, time.UTC)
	tripB.Arrival = time.Date(2026, 3, 10, 20, 0, 0, 0, time.UTC)
	tripB.DepartureLocalDate = time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	mustApply(t, g, tripB)
	allocate(t, g, "V0106", "12345", "40512")
	allocB := allocate(t, g, "V0107", "12345", "40513")

	// Nova versão de A passa a sobrepor B.
	newer := storeTrip("V0106", baseUpdatedAt.Add(time.Minute))
	newer.Departure = time.Date(2026, 3, 10, 15, 0, 0, 0, time.UTC)
	newer.Arrival = time.Date(2026, 3, 10, 18, 0, 0, 0, time.UTC)
	newer.DepartureLocalDate = time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	out := mustApply(t, g, newer)

	if out.Status != StatusUpdated || len(out.Errs) > 0 || !out.AllocationReleased {
		t.Fatalf("outcome: got %+v, want updated with allocation released", out)
	}
	if code, _ := dispatch.ErrorCode(out.ReleaseReason); code != "driver_overlap" {
		t.Errorf("release reason: got %v (%s), want driver_overlap", out.ReleaseReason, code)
	}
	assertSameContent(t, loadTrip(t, g, "V0106"), newer)
	if n := len(loadAllocations(t, g, "V0106")); n != 0 {
		t.Errorf("allocations of A: got %d, want 0", n)
	}
	gotB := loadAllocations(t, g, "V0107")
	if len(gotB) != 1 || gotB[0].DriverRegistration != allocB.DriverRegistration ||
		!gotB[0].Departure.Equal(allocB.Departure) || !gotB[0].Arrival.Equal(allocB.Arrival) {
		t.Errorf("allocation of B: got %+v, want %+v", gotB, allocB)
	}
}

func TestApply_AllocationKeptWhenScheduleUnchanged(t *testing.T) {
	// Fuso fixo de -4h para representar o mesmo instante com outro horário de parede.
	amt := time.FixedZone("AMT", -4*60*60)
	cases := []struct {
		name   string
		change func(*domain.Trip)
	}{
		{"only line_code", func(tr *domain.Trip) { tr.LineCode = "L200" }},
		{"same instant in other location", func(tr *domain.Trip) {
			tr.Departure = tr.Departure.In(amt)
			tr.Arrival = tr.Arrival.In(amt)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := testdb.Pool(t)
			mustApply(t, g, storeTrip("V0108", baseUpdatedAt))
			alloc := allocate(t, g, "V0108", "12345", "40512")

			newer := storeTrip("V0108", baseUpdatedAt.Add(time.Minute))
			tc.change(&newer)
			out := mustApply(t, g, newer)

			if out.Status != StatusUpdated || len(out.Errs) > 0 || out.AllocationReleased {
				t.Fatalf("outcome: got %+v, want updated without release", out)
			}
			assertSameContent(t, loadTrip(t, g, "V0108"), newer)
			got := loadAllocations(t, g, "V0108")
			if len(got) != 1 || !got[0].Departure.Equal(alloc.Departure) || !got[0].Arrival.Equal(alloc.Arrival) {
				t.Errorf("allocation: got %+v, want kept %+v", got, alloc)
			}
		})
	}
}
