package schedule

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/kernel"
	"mplan/internal/platform/clock"
	"mplan/internal/platform/testdb"
)

var generatedAt = time.Date(2026, 12, 1, 14, 5, 0, 0, time.UTC)

// getExport chama GET via ServeMux, para que r.PathValue("code") funcione como na API.
func getExport(t *testing.T, g *pgxpool.Pool, target string) *httptest.ResponseRecorder {
	t.Helper()
	return getExportWith(t, g, testdb.Zones(t, g), target)
}

func getExportWith(t *testing.T, g *pgxpool.Pool, zones kernel.Zones, target string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("GET /garages/{code}/export", ExportHandler(g, zones, clock.Fixed(generatedAt)))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func assertExportError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, status, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want application/json; charset=utf-8", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != "" {
		t.Fatalf("Content-Disposition = %q, want none on error", cd)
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

func assertFile(t *testing.T, rec *httptest.ResponseRecorder, filename string) []byte {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want text/plain; charset=utf-8", ct)
	}
	want := `attachment; filename="` + filename + `"`
	if cd := rec.Header().Get("Content-Disposition"); cd != want {
		t.Fatalf("Content-Disposition = %q, want %q", cd, want)
	}
	return rec.Body.Bytes()
}

// seedGAR01 grava em GAR01/2026-12-01 a viagem do enunciado alocada, uma
// pendente e uma alocada e depois cancelada.
func seedGAR01(t *testing.T, g *pgxpool.Pool) {
	t.Helper()
	allocate(t, g, createTrip(t, g, fixture{id: "V20261201001", garage: "GAR01", origin: "CBA", dest: "GYN", depLocal: "2026-12-01T20:00:00", arrLocal: "2026-12-02T11:00:00"}))
	createTrip(t, g, fixture{id: "V20261201002", garage: "GAR01", origin: "BSB", dest: "GYN", depLocal: "2026-12-01T08:00:00", arrLocal: "2026-12-01T11:00:00"})
	cancelled := createTrip(t, g, fixture{id: "V20261201003", garage: "GAR01", origin: "BSB", dest: "GYN", depLocal: "2026-12-01T09:00:00", arrLocal: "2026-12-01T12:00:00"})
	allocate(t, g, cancelled)
	cancel(t, g, cancelled)
}

func TestExport_InvalidDate(t *testing.T) {
	testdb.SkipIfShort(t)
	g := testdb.Pool(t)
	queries := map[string]string{
		"missing":      "",
		"empty":        "?date=",
		"not calendar": "?date=2026-02-30",
		"repeated":     "?date=2026-12-01&date=2026-12-02",
		"wrong format": "?date=01/12/2026",
	}
	// Garagem inexistente também recebe 400: a data é validada antes do banco.
	for _, garage := range []string{"GAR01", "NOPE"} {
		for name, q := range queries {
			t.Run(garage+"/"+name, func(t *testing.T) {
				rec := getExport(t, g, "/garages/"+garage+"/export"+q)
				assertExportError(t, rec, http.StatusBadRequest, "invalid_date")
			})
		}
	}
}

func TestExport_GarageNotFound(t *testing.T) {
	testdb.SkipIfShort(t)
	g := testdb.Pool(t)
	// gar01: a comparação do código diferencia caixa.
	for _, code := range []string{"NOPE", "gar01"} {
		t.Run(code, func(t *testing.T) {
			rec := getExport(t, g, "/garages/"+code+"/export?date=2026-12-01")
			assertExportError(t, rec, http.StatusNotFound, "garage_not_found")
		})
	}
}

func TestExport_ExportsSchedule(t *testing.T) {
	testdb.SkipIfShort(t)
	g := testdb.Pool(t)
	seedGAR01(t, g)

	body := assertFile(t, getExport(t, g, "/garages/GAR01/export?date=2026-12-01"), "escala-GAR01-20261201.txt")

	date := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	trips, err := ForGarageDate(context.Background(), g, testdb.Zones(t, g), "GAR01", date)
	if err != nil {
		t.Fatalf("ForGarageDate: %v", err)
	}
	want, err := Encode("GAR01", date, generatedAt, trips)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(body, want) {
		t.Fatalf("body =\n%q\nwant\n%q", body, want)
	}

	got := lines(body)
	if len(got) != 5 || len(body) != 81*5 {
		t.Fatalf("lines = %d, bytes = %d, want 5 lines and 405 bytes; body = %q", len(got), len(body), body)
	}
	if want := "1GAR01 2026120120261201140500"; !strings.HasPrefix(got[0], want) {
		t.Errorf("header = %q, want prefix %q", got[0], want)
	}
	if want := "2000003V20261201001L1020 CBAGYN2026120120002026120211000001234540512 A" + strings.Repeat(" ", 10); got[3] != want {
		t.Errorf("challenge line = %q, want %q", got[3], want)
	}
	// Alocada e depois cancelada → C, sem motorista nem veículo.
	if c := got[2]; c[:7] != "2000002" || c[7:19] != "V20261201003" || c[55:70] != "00000000      C" {
		t.Errorf("cancelled line = %q, want V20261201003 with 00000000, blank prefix and C", c)
	}
	if want := "9000003000001000001" + strings.Repeat(" ", 61); got[4] != want {
		t.Errorf("footer = %q, want %q", got[4], want)
	}
}

func TestExport_SameTripsAndOrderAsQuery(t *testing.T) {
	testdb.SkipIfShort(t)
	g := testdb.Pool(t)
	seedGAR01(t, g)
	// Mesmo instante de partida que V20261201002: desempata por external_id.
	createTrip(t, g, fixture{id: "V20261201000", garage: "GAR01", origin: "BSB", dest: "GYN", depLocal: "2026-12-01T08:00:00", arrLocal: "2026-12-01T11:00:00"})
	// Outra data e outra garagem não entram.
	createTrip(t, g, fixture{id: "V20261202001", garage: "GAR01", origin: "BSB", dest: "GYN", depLocal: "2026-12-02T08:00:00", arrLocal: "2026-12-02T11:00:00"})

	body := assertFile(t, getExport(t, g, "/garages/GAR01/export?date=2026-12-01"), "escala-GAR01-20261201.txt")

	trips, err := ForGarageDate(context.Background(), g, testdb.Zones(t, g), "GAR01", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("ForGarageDate: %v", err)
	}
	var want []string
	for _, tr := range trips {
		want = append(want, tr.ExternalID)
	}
	var got []string
	for _, l := range lines(body) {
		if l[0] == '2' {
			got = append(got, strings.TrimRight(l[7:19], " "))
		}
	}
	if strings.Join(got, ",") != strings.Join(want, ",") || len(want) != 4 {
		t.Fatalf("detail external_ids = %v, want %v (4 trips)", got, want)
	}
}

func TestExport_EmptyDay(t *testing.T) {
	testdb.SkipIfShort(t)
	g := testdb.Pool(t)
	seedGAR01(t, g)

	body := assertFile(t, getExport(t, g, "/garages/GAR01/export?date=2026-12-03"), "escala-GAR01-20261203.txt")
	if len(body) != 162 {
		t.Fatalf("len(body) = %d, want 162; body = %q", len(body), body)
	}
	want := "1GAR01 2026120320261201140500" + strings.Repeat(" ", 51) + "\n" +
		"9000000000000000000" + strings.Repeat(" ", 61) + "\n"
	if string(body) != want {
		t.Fatalf("body = %q, want %q", body, want)
	}
}

func TestExport_QueryErrorSendsNoFile(t *testing.T) {
	testdb.SkipIfShort(t)
	g := testdb.Pool(t)
	seedGAR01(t, g)
	zones := testdb.Zones(t, g)
	addTerminalAfterStartup(t, g, "ZZZ", "BSB")

	rec := getExportWith(t, g, zones, "/garages/GAR01/export?date=2026-12-01")
	assertExportError(t, rec, http.StatusInternalServerError, "internal_error")
	for _, l := range strings.Split(rec.Body.String(), "\n") {
		if strings.HasPrefix(l, "1GAR01") {
			t.Fatalf("body has file header line: %q", rec.Body.String())
		}
	}
}
