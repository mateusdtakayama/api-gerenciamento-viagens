package schedule

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/kernel"
	"mplan/internal/platform/testdb"
)

// getSchedule chama GET via ServeMux, para que r.PathValue("code") funcione como na API.
// O Content-Type JSON é exigido em toda resposta, de sucesso ou de erro.
func getSchedule(t *testing.T, g *pgxpool.Pool, target string) *httptest.ResponseRecorder {
	t.Helper()
	return getScheduleWith(t, g, testdb.Zones(t, g), target)
}

func getScheduleWith(t *testing.T, g *pgxpool.Pool, zones kernel.Zones, target string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("GET /garages/{code}/daily-schedule", DailyHandler(g, zones))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want application/json; charset=utf-8; status = %d", ct, rec.Code)
	}
	return rec
}

func assertDailyError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, status, rec.Body.String())
	}
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error body: %v; body = %s", err, rec.Body.String())
	}
	if body.Error.Code != code || body.Error.Message == "" {
		t.Fatalf("error = %+v, want %s with message", body.Error, code)
	}
}

func decodeOK(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode body: %v; body = %s", err, rec.Body.String())
	}
	return got
}

func tripsOf(t *testing.T, got map[string]any) []map[string]any {
	t.Helper()
	raw, ok := got["trips"].([]any)
	if !ok {
		t.Fatalf("trips = %#v, want JSON array", got["trips"])
	}
	out := make([]map[string]any, len(raw))
	for i, v := range raw {
		m, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("trips[%d] = %#v, want object", i, v)
		}
		out[i] = m
	}
	return out
}

func TestDaily_InvalidDate(t *testing.T) {
	g := testdb.Pool(t)
	queries := map[string]string{
		"missing":       "",
		"empty":         "?date=",
		"not calendar":  "?date=2026-02-30",
		"wrong format":  "?date=01/12/2026",
		"repeated":      "?date=2026-12-01&date=2026-12-02",
		"other param":   "?day=2026-12-01",
		"with time":     "?date=2026-12-01T00:00:00",
		"no zero pad":   "?date=2026-12-1",
		"trailing junk": "?date=2026-12-01x",
	}
	// Garagem inexistente também recebe 400: a data é validada antes do banco.
	for _, garage := range []string{"GAR01", "NOPE"} {
		for name, q := range queries {
			t.Run(garage+"/"+name, func(t *testing.T) {
				rec := getSchedule(t, g, "/garages/"+garage+"/daily-schedule"+q)
				assertDailyError(t, rec, http.StatusBadRequest, "invalid_date")
			})
		}
	}
}

func TestDaily_GarageNotFound(t *testing.T) {
	g := testdb.Pool(t)
	// gar01: a comparação do código diferencia caixa.
	for _, code := range []string{"NOPE", "gar01"} {
		t.Run(code, func(t *testing.T) {
			rec := getSchedule(t, g, "/garages/"+code+"/daily-schedule?date=2026-12-01")
			assertDailyError(t, rec, http.StatusNotFound, "garage_not_found")
		})
	}
}

func TestDaily_EmptyDay(t *testing.T) {
	g := testdb.Pool(t)
	// Viagem em outra data, para garantir que o filtro não a traz.
	createTrip(t, g, fixture{id: "V1", garage: "GAR01", origin: "CBA", dest: "GYN", depLocal: "2026-12-01T20:00:00", arrLocal: "2026-12-02T11:00:00", status: kernel.StatusScheduled})

	rec := getSchedule(t, g, "/garages/GAR01/daily-schedule?date=2026-12-02")
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"trips":[]`)) {
		t.Fatalf("body = %s, want \"trips\":[] in raw JSON", rec.Body.String())
	}
	got := decodeOK(t, rec)
	if got["garage_code"] != "GAR01" || got["date"] != "2026-12-02" {
		t.Fatalf("body = %v, want garage_code GAR01 and date 2026-12-02", got)
	}
	if trips := tripsOf(t, got); len(trips) != 0 {
		t.Fatalf("trips = %v, want empty", trips)
	}
}

func TestDaily_AllocatedOvernightTrip(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTrip(t, g, fixture{id: "V20261201001", garage: "GAR01", origin: "CBA", dest: "GYN", depLocal: "2026-12-01T20:00:00", arrLocal: "2026-12-02T11:00:00", status: kernel.StatusScheduled})
	allocate(t, g, trip)

	got := decodeOK(t, getSchedule(t, g, "/garages/GAR01/daily-schedule?date=2026-12-01"))
	if got["garage_code"] != "GAR01" || got["date"] != "2026-12-01" {
		t.Fatalf("body = %v, want garage_code GAR01 and date 2026-12-01", got)
	}
	trips := tripsOf(t, got)
	if len(trips) != 1 {
		t.Fatalf("trips = %v, want 1", trips)
	}
	want := map[string]any{
		"external_id": "V20261201001",
		"line_code":   "L1020",
		"origin":      "CBA",
		"destination": "GYN",
		"departure":   "2026-12-01T20:00:00-04:00",
		"arrival":     "2026-12-02T11:00:00-03:00",
		"status":      "scheduled",
	}
	for k, v := range want {
		if trips[0][k] != v {
			t.Errorf("%s = %v, want %v", k, trips[0][k], v)
		}
	}
	alloc, ok := trips[0]["allocation"].(map[string]any)
	if !ok || alloc["driver_registration"] != "12345" || alloc["vehicle_prefix"] != "40512" {
		t.Fatalf("allocation = %#v, want 12345/40512", trips[0]["allocation"])
	}
	if len(trips[0]) != len(want)+1 {
		t.Errorf("trip keys = %v, want exactly the contract fields", trips[0])
	}
}

func TestDaily_NullAllocation(t *testing.T) {
	g := testdb.Pool(t)
	createTrip(t, g, fixture{id: "V1", garage: "GAR01", origin: "BSB", dest: "GYN", depLocal: "2026-12-01T08:00:00", arrLocal: "2026-12-01T11:00:00", status: kernel.StatusScheduled})
	createTrip(t, g, fixture{id: "V2", garage: "GAR01", origin: "BSB", dest: "GYN", depLocal: "2026-12-01T09:00:00", arrLocal: "2026-12-01T12:00:00", status: kernel.StatusCancelled})

	rec := getSchedule(t, g, "/garages/GAR01/daily-schedule?date=2026-12-01")
	if n := bytes.Count(rec.Body.Bytes(), []byte(`"allocation":null`)); n != 2 {
		t.Fatalf("body = %s, want 2 \"allocation\":null in raw JSON, got %d", rec.Body.String(), n)
	}
	trips := tripsOf(t, decodeOK(t, rec))
	if len(trips) != 2 {
		t.Fatalf("trips = %v, want 2", trips)
	}
	for i, status := range []string{"scheduled", "cancelled"} {
		v, ok := trips[i]["allocation"]
		if !ok || v != nil {
			t.Errorf("trips[%d] allocation = %#v (present %v), want null", i, v, ok)
		}
		if trips[i]["status"] != status {
			t.Errorf("trips[%d] status = %v, want %s", i, trips[i]["status"], status)
		}
	}
}

// Terminal fora do Zones da subida: 500, nunca um horário no fuso errado.
func TestDaily_TerminalOutsideZones(t *testing.T) {
	g := testdb.Pool(t)
	zones := testdb.Zones(t, g)
	addTerminalAfterStartup(t, g, "ZZZ", "BSB")

	assertDailyError(t, getScheduleWith(t, g, zones, "/garages/GAR01/daily-schedule?date=2026-12-01"),
		http.StatusInternalServerError, "internal_error")
}
