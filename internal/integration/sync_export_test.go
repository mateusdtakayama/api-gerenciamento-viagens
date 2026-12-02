package integration_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mplan/internal/legacysync"
	"mplan/internal/platform/clock"
	"mplan/internal/platform/testdb"
	"mplan/internal/schedule"
)

// Um item com acento não pode chegar ao banco: o export recusa texto fora de
// ASCII e responderia 500 para a garagem e o dia inteiros.
func TestSyncRejectsNonASCIIAndExportStillWorks(t *testing.T) {
	pool := testdb.Pool(t)

	body := `{"trips":[
	 {"external_id":"V20261201001","garage_code":"GAR01","line_code":"L1020","origin":"CBA","destination":"GYN",
	  "departure":"2026-12-01T20:00:00","arrival":"2026-12-02T11:00:00","status":"scheduled","updated_at":"2026-12-01T14:05:00Z"},
	 {"external_id":"V20261201002","garage_code":"GAR01","line_code":"L1Ç20","origin":"BSB","destination":"MAO",
	  "departure":"2026-12-01T08:00:00","arrival":"2026-12-01T18:30:00","status":"scheduled","updated_at":"2026-12-01T14:05:00Z"}]}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/sync/trips", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	legacysync.Handler(pool, testdb.Zones(t, pool), 8*time.Hour).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("sync status = %d; body = %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Results []struct {
			Status string `json:"status"`
			Error  *struct {
				Code  string `json:"code"`
				Field string `json:"field"`
			} `json:"error"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got := resp.Results[0].Status; got != legacysync.StatusCreated {
		t.Errorf("results[0].status = %s, want created", got)
	}
	r := resp.Results[1]
	if r.Status != legacysync.StatusFailed || r.Error == nil ||
		r.Error.Code != "invalid_field" || r.Error.Field != "line_code" {
		t.Errorf("results[1] = %+v (error %+v), want failed invalid_field em line_code", r, r.Error)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /garages/{code}/export", schedule.ExportHandler(pool, testdb.Zones(t, pool), clock.Fixed(time.Date(2026, 12, 1, 14, 5, 0, 0, time.UTC))))
	exp := httptest.NewRecorder()
	mux.ServeHTTP(exp, httptest.NewRequest(http.MethodGet, "/garages/GAR01/export?date=2026-12-01", nil))
	if exp.Code != http.StatusOK {
		t.Fatalf("export status = %d, want 200; body = %s", exp.Code, exp.Body.String())
	}
	if lines := strings.Count(exp.Body.String(), "\n"); lines != 3 {
		t.Errorf("export lines = %d, want 3 (header, 1 detail, footer)", lines)
	}
}
