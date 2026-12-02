package legacysync

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/kernel"
	"mplan/internal/platform/testdb"
)

// validItem é o item do enunciado (CBA 20:00 → GYN 11:00) com o external_id
// e o updated_at informados.
func validItem(externalID, updatedAt string) map[string]any {
	return map[string]any{
		"external_id": externalID,
		"garage_code": "GAR01",
		"line_code":   "L1020",
		"origin":      "CBA",
		"destination": "GYN",
		"departure":   "2026-12-01T20:00:00",
		"arrival":     "2026-12-02T11:00:00",
		"status":      "scheduled",
		"updated_at":  updatedAt,
	}
}

type syncResponse struct {
	Summary struct {
		Received     int `json:"received"`
		Created      int `json:"created"`
		Updated      int `json:"updated"`
		Unchanged    int `json:"unchanged"`
		IgnoredStale int `json:"ignored_stale"`
		Failed       int `json:"failed"`
	} `json:"summary"`
	Results []struct {
		Index              int            `json:"index"`
		ExternalID         string         `json:"external_id"`
		Status             string         `json:"status"`
		Reactivated        bool           `json:"reactivated"`
		AllocationReleased bool           `json:"allocation_released"`
		ReleaseReason      *reasonDTO     `json:"release_reason"`
		Error              *itemErrorDTO  `json:"error"`
		Errors             []itemErrorDTO `json:"errors"`
	} `json:"results"`
}

func post(t *testing.T, g *pgxpool.Pool, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/sync/trips", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	Handler(g, testdb.Zones(t, g), 8*time.Hour).ServeHTTP(rec, req)
	return rec
}

func postTrips(t *testing.T, g *pgxpool.Pool, trips ...any) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]any{"trips": trips})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return post(t, g, string(body))
}

func syncOK(t *testing.T, g *pgxpool.Pool, trips ...any) syncResponse {
	t.Helper()
	rec := postTrips(t, g, trips...)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var resp syncResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v; body = %s", err, rec.Body.String())
	}
	if len(resp.Results) != len(trips) || resp.Summary.Received != len(trips) {
		t.Fatalf("got %d results, received %d; want %d", len(resp.Results), resp.Summary.Received, len(trips))
	}
	for i, r := range resp.Results {
		if r.Index != i {
			t.Fatalf("results[%d].index = %d", i, r.Index)
		}
	}
	return resp
}

func assertErrorCode(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, status, rec.Body.String())
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error body: %v; body = %s", err, rec.Body.String())
	}
	if body.Error.Code != code {
		t.Fatalf("error.code = %q, want %q", body.Error.Code, code)
	}
}

func countTrips(t *testing.T, g *pgxpool.Pool) int64 {
	t.Helper()
	var n int64
	if err := g.QueryRow(context.Background(), `SELECT count(*) FROM trips`).Scan(&n); err != nil {
		t.Fatalf("count trips: %v", err)
	}
	return n
}

// emptyItems gera n itens vazios: falham no Validate sem tocar no banco.
func emptyItems(n int) []any {
	items := make([]any, n)
	for i := range items {
		items[i] = map[string]any{}
	}
	return items
}

func TestHandler_InvalidJSON(t *testing.T) {
	g := testdb.Pool(t)
	tests := []struct {
		name string
		body string
	}{
		{"malformed", `{"trips": [`},
		{"unknown field", `{"trips": [], "extra": 1}`},
		{"unknown item field", `{"trips": [{"external_id": "V1", "foo": "bar"}]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertErrorCode(t, post(t, g, tt.body), http.StatusBadRequest, "invalid_json")
		})
	}
}

func TestHandler_EmptyBatch(t *testing.T) {
	g := testdb.Pool(t)
	for _, body := range []string{`{}`, `{"trips": null}`, `{"trips": []}`} {
		t.Run(body, func(t *testing.T) {
			assertErrorCode(t, post(t, g, body), http.StatusUnprocessableEntity, "empty_batch")
		})
	}
}

func TestHandler_BatchSizeLimit(t *testing.T) {
	g := testdb.Pool(t)

	assertErrorCode(t, postTrips(t, g, emptyItems(1001)...), http.StatusUnprocessableEntity, "batch_too_large")

	resp := syncOK(t, g, emptyItems(1000)...)
	if resp.Summary.Failed != 1000 {
		t.Fatalf("summary = %+v, want 1000 failed", resp.Summary)
	}
}

func TestHandler_MixedBatch(t *testing.T) {
	g := testdb.Pool(t)
	invalid := validItem("V20261201002", "2026-12-01T14:05:00Z")
	invalid["status"] = "delayed"
	unknown := validItem("V20261201003", "2026-12-01T14:05:00Z")
	unknown["origin"] = "XYZ"

	resp := syncOK(t, g, validItem("V20261201001", "2026-12-01T14:05:00Z"), invalid, unknown)

	want := []struct {
		externalID, status, code, field string
	}{
		{"V20261201001", StatusCreated, "", ""},
		{"V20261201002", StatusFailed, "invalid_field", "status"},
		{"V20261201003", StatusFailed, "unknown_terminal", "origin"},
	}
	for i, w := range want {
		r := resp.Results[i]
		if r.ExternalID != w.externalID || r.Status != w.status {
			t.Errorf("results[%d] = %+v, want %s %s", i, r, w.externalID, w.status)
		}
		if w.code == "" {
			if r.Error != nil {
				t.Errorf("results[%d].error = %+v, want nil", i, r.Error)
			}
			continue
		}
		if r.Error == nil || r.Error.Code != w.code || r.Error.Field != w.field || r.Error.Message == "" {
			t.Errorf("results[%d].error = %+v, want %s/%s", i, r.Error, w.code, w.field)
		}
	}
	s := resp.Summary
	if s.Received != 3 || s.Created != 1 || s.Updated != 0 || s.IgnoredStale != 0 || s.Failed != 2 {
		t.Errorf("summary = %+v", s)
	}
	if n := countTrips(t, g); n != 1 {
		t.Errorf("trips in db = %d, want 1", n)
	}
	loadTrip(t, g, "V20261201001")
}

func TestHandler_ResendSameBatchUnchanged(t *testing.T) {
	g := testdb.Pool(t)
	batch := []any{
		validItem("V20261201001", "2026-12-01T14:05:00Z"),
		validItem("V20261201002", "2026-12-01T14:05:00Z"),
	}
	first := syncOK(t, g, batch...)
	if first.Summary.Created != 2 {
		t.Fatalf("first summary = %+v, want 2 created", first.Summary)
	}

	second := syncOK(t, g, batch...)
	for i, r := range second.Results {
		if r.Status != StatusUnchanged {
			t.Errorf("results[%d].status = %s, want unchanged", i, r.Status)
		}
	}
	if s := second.Summary; s.Unchanged != 2 || s.IgnoredStale != 0 || s.Created != 0 || s.Updated != 0 || s.Failed != 0 {
		t.Errorf("second summary = %+v", s)
	}
}

// O Postgres guarda timestamptz em microssegundos. Sem truncar na entrada, o
// valor do lote (nanossegundos) fica sempre "mais novo" que o gravado, e o
// reenvio vira updated.
func TestHandler_ResendWithNanosecondsUnchanged(t *testing.T) {
	g := testdb.Pool(t)
	item := validItem("V20261201001", "2026-12-01T14:05:00.1234564Z")

	if first := syncOK(t, g, item); first.Results[0].Status != StatusCreated {
		t.Fatalf("first status = %s, want created", first.Results[0].Status)
	}
	second := syncOK(t, g, item)
	if got := second.Results[0].Status; got != StatusUnchanged {
		t.Errorf("resend status = %s, want unchanged", got)
	}

	want := time.Date(2026, 12, 1, 14, 5, 0, 123456000, time.UTC)
	if got := loadTrip(t, g, "V20261201001").SourceUpdatedAt; !got.Equal(want) {
		t.Errorf("source_updated_at = %v, want %v", got, want)
	}
}

// Duas versões que só diferem abaixo do microssegundo são a mesma versão.
func TestHandler_SubMicrosecondNewerVersionUnchanged(t *testing.T) {
	g := testdb.Pool(t)
	syncOK(t, g, validItem("V20261201001", "2026-12-01T14:05:00.123456Z"))

	newer := validItem("V20261201001", "2026-12-01T14:05:00.123456999Z")
	newer["line_code"] = "L2000"
	if got := syncOK(t, g, newer).Results[0].Status; got != StatusUnchanged {
		t.Errorf("status = %s, want unchanged", got)
	}
	if got := loadTrip(t, g, "V20261201001").LineCode; got != "L1020" {
		t.Errorf("line_code = %s, want L1020 (unchanged)", got)
	}
}

func TestHandler_DuplicateExternalIDAppliedInOrder(t *testing.T) {
	tests := []struct {
		name         string
		secondUpdate string
		wantSecond   string
	}{
		{"same updated_at", "2026-12-01T14:05:00Z", StatusUnchanged},
		{"newer updated_at", "2026-12-01T14:06:00Z", StatusUpdated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := testdb.Pool(t)
			second := validItem("V20261201001", tt.secondUpdate)
			second["line_code"] = "L2000"

			resp := syncOK(t, g, validItem("V20261201001", "2026-12-01T14:05:00Z"), second)

			if resp.Results[0].Status != StatusCreated || resp.Results[1].Status != tt.wantSecond {
				t.Fatalf("statuses = %s, %s; want created, %s", resp.Results[0].Status, resp.Results[1].Status, tt.wantSecond)
			}
			wantLine := "L1020"
			if tt.wantSecond == StatusUpdated {
				wantLine = "L2000"
			}
			if got := loadTrip(t, g, "V20261201001").LineCode; got != wantLine {
				t.Errorf("line_code = %s, want %s", got, wantLine)
			}
		})
	}
}

func TestHandler_OptionalKeysOnlyWhenRelevant(t *testing.T) {
	g := testdb.Pool(t)
	syncOK(t, g, validItem("V20261201001", "2026-12-01T14:05:00Z"))
	allocate(t, g, "V20261201001", "12345", "40512")

	cancel := validItem("V20261201001", "2026-12-01T15:00:00Z")
	cancel["status"] = "cancelled"
	invalid := validItem("", "2026-12-01T15:00:00Z")
	rec := postTrips(t, g, cancel, validItem("V20261201002", "2026-12-01T15:00:00Z"), invalid)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
	}

	var raw struct {
		Results []map[string]json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(raw.Results) != 3 {
		t.Fatalf("results = %d, want 3", len(raw.Results))
	}
	tests := []struct {
		hasReleased, hasError bool
		status                string
	}{
		{true, false, `"updated"`},
		{false, false, `"created"`},
		{false, true, `"failed"`},
	}
	// reactivated só aparece quando reativa; release_reason, só com
	// allocation_released; errors, só com error.
	for i, tt := range tests {
		r := raw.Results[i]
		if string(r["status"]) != tt.status {
			t.Errorf("results[%d].status = %s, want %s", i, r["status"], tt.status)
		}
		released, ok := r["allocation_released"]
		if ok != tt.hasReleased || (ok && string(released) != "true") {
			t.Errorf("results[%d].allocation_released = %s (present=%v), want present=%v", i, released, ok, tt.hasReleased)
		}
		if _, ok := r["error"]; ok != tt.hasError {
			t.Errorf("results[%d] has error = %v, want %v", i, ok, tt.hasError)
		}
		if _, ok := r["errors"]; ok != tt.hasError {
			t.Errorf("results[%d] has errors = %v, want %v", i, ok, tt.hasError)
		}
		if _, ok := r["release_reason"]; ok != tt.hasReleased {
			t.Errorf("results[%d] has release_reason = %v, want %v", i, ok, tt.hasReleased)
		}
		if _, ok := r["reactivated"]; ok {
			t.Errorf("results[%d] has reactivated, want absent", i)
		}
	}
	if got := string(raw.Results[0]["release_reason"]); got != `{"code":"trip_cancelled","message":"trip was cancelled by the legacy system"}` {
		t.Errorf("release_reason = %s", got)
	}
	if n := len(loadAllocations(t, g, "V20261201001")); n != 0 {
		t.Errorf("allocations = %d, want 0", n)
	}
}

// failOnInsert instala, até o fim do teste, um trigger que faz o INSERT da
// viagem externalID falhar no banco: um erro de infraestrutura para o Apply.
func failOnInsert(t *testing.T, g *pgxpool.Pool, externalID string) {
	t.Helper()
	stmts := []string{
		fmt.Sprintf(`CREATE FUNCTION test_fail_insert() RETURNS trigger AS $$
			BEGIN
				IF NEW.external_id = '%s' THEN RAISE EXCEPTION 'boom: simulated failure'; END IF;
				RETURN NEW;
			END $$ LANGUAGE plpgsql`, externalID),
		`CREATE TRIGGER test_fail_insert BEFORE INSERT ON trips FOR EACH ROW EXECUTE FUNCTION test_fail_insert()`,
	}
	for _, s := range stmts {
		testdb.Exec(t, g, s)
	}
	t.Cleanup(func() {
		if _, err := g.Exec(context.Background(), `DROP FUNCTION IF EXISTS test_fail_insert() CASCADE`); err != nil {
			t.Errorf("drop trigger: %v", err)
		}
	})
}

func TestHandler_ApplyErrorBecomesInternalError(t *testing.T) {
	g := testdb.Pool(t)
	failOnInsert(t, g, "V20261201001")

	rec := postTrips(t, g,
		validItem("V20261201001", "2026-12-01T14:05:00Z"),
		validItem("V20261201002", "2026-12-01T14:05:00Z"),
	)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("boom")) {
		t.Fatalf("body leaks internal error: %s", rec.Body.String())
	}
	var resp syncResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	r := resp.Results[0]
	if r.Status != StatusFailed || r.Error == nil || r.Error.Code != "internal_error" || r.Error.Message != "unexpected error" {
		t.Errorf("results[0] = %+v, error = %+v; want failed/internal_error", r, r.Error)
	}
	if len(r.Errors) != 1 || r.Errors[0] != *r.Error {
		t.Errorf("results[0].errors = %+v, want só o internal_error", r.Errors)
	}
	if resp.Results[1].Status != StatusCreated {
		t.Errorf("results[1].status = %s, want created", resp.Results[1].Status)
	}
	if s := resp.Summary; s.Created != 1 || s.Failed != 1 {
		t.Errorf("summary = %+v", s)
	}
}

// O item falho traz todos os erros em errors, e error continua igual ao
// primeiro. Formato primeiro; os de cadastro só se o formato passar.
func TestHandler_AllItemErrors(t *testing.T) {
	g := testdb.Pool(t)
	format := validItem("V20261201001", "ontem")
	format["line_code"] = ""
	format["status"] = "done"
	lookup := validItem("V20261201002", "2026-12-01T14:05:00Z")
	lookup["garage_code"] = "GAR99"
	lookup["origin"] = "XYZ"

	resp := syncOK(t, g, format, lookup)

	want := [][]string{
		{"invalid_field/line_code", "invalid_field/status", "invalid_field/updated_at"},
		{"unknown_garage/garage_code", "unknown_terminal/origin"},
	}
	for i, w := range want {
		r := resp.Results[i]
		got := make([]string, len(r.Errors))
		for j, e := range r.Errors {
			got[j] = e.Code + "/" + e.Field
		}
		if strings.Join(got, ",") != strings.Join(w, ",") {
			t.Errorf("results[%d].errors = %v, want %v", i, got, w)
		}
		if r.Error == nil || len(r.Errors) == 0 || *r.Error != r.Errors[0] {
			t.Errorf("results[%d].error = %+v, want errors[0]", i, r.Error)
		}
	}
	if resp.Summary.Failed != 2 {
		t.Errorf("summary = %+v, want 2 failed", resp.Summary)
	}
}

// O legado reativa uma viagem cancelada; a resposta traz reactivated: true.
func TestHandler_Reactivation(t *testing.T) {
	g := testdb.Pool(t)
	cancelled := validItem("V20261201001", "2026-12-01T14:05:00Z")
	cancelled["status"] = "cancelled"
	syncOK(t, g, cancelled)

	resp := syncOK(t, g, validItem("V20261201001", "2026-12-01T15:00:00Z"))

	r := resp.Results[0]
	if r.Status != StatusUpdated || !r.Reactivated || r.AllocationReleased {
		t.Fatalf("result = %+v, want updated and reactivated", r)
	}
	if got := loadTrip(t, g, "V20261201001").Status; got != "scheduled" {
		t.Errorf("status = %s, want scheduled", got)
	}
}

// Um reagendamento que viola o descanso libera a alocação; release_reason
// traz o code e a mensagem da regra da alocação.
func TestHandler_RescheduleReleaseReason(t *testing.T) {
	g := testdb.Pool(t)
	// V1: CBA 01/12 20:00 → GYN 02/12 11:00. V2: GYN 02/12 15:00 → BSB 02/12 18:00.
	v2 := validItem("V20261201002", "2026-12-01T14:05:00Z")
	v2["origin"], v2["destination"] = "GYN", "BSB"
	v2["departure"], v2["arrival"] = "2026-12-02T15:00:00", "2026-12-02T18:00:00"
	syncOK(t, g, validItem("V20261201001", "2026-12-01T14:05:00Z"), v2)
	allocate(t, g, "V20261201001", "12345", "40512")
	allocate(t, g, "V20261201002", "12345", "40513")

	// V1 passa a chegar 13:00: só 2h antes de V2, menos que as 8h de descanso.
	later := validItem("V20261201001", "2026-12-01T15:00:00Z")
	later["arrival"] = "2026-12-02T13:00:00"
	resp := syncOK(t, g, later)

	r := resp.Results[0]
	if r.Status != StatusUpdated || !r.AllocationReleased || r.ReleaseReason == nil {
		t.Fatalf("result = %+v, want updated with release_reason", r)
	}
	want := reasonDTO{"driver_rest_violation", "driver would not have the minimum rest relative to trip V20261201002"}
	if *r.ReleaseReason != want {
		t.Errorf("release_reason = %+v, want %+v", *r.ReleaseReason, want)
	}
	if n := len(loadAllocations(t, g, "V20261201002")); n != 1 {
		t.Errorf("allocations of V2 = %d, want 1 (intacta)", n)
	}
}

// O sync usa os fusos recebidos na subida, não lê terminals a cada lote: um
// terminal que existe no banco, mas não está no Zones, é unknown_terminal.
func TestHandler_UsesStartupZones(t *testing.T) {
	g := testdb.Pool(t)
	zones, err := kernel.NewZones(map[string]string{"GYN": "America/Sao_Paulo"}) // sem CBA
	if err != nil {
		t.Fatalf("NewZones: %v", err)
	}
	body, err := json.Marshal(map[string]any{"trips": []any{validItem("V20261201001", "2026-12-01T14:05:00Z")}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/sync/trips", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	Handler(g, zones, 8*time.Hour).ServeHTTP(rec, req)

	var resp syncResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s, err = %v", rec.Code, rec.Body.String(), err)
	}
	r := resp.Results[0]
	if r.Status != StatusFailed || r.Error == nil || r.Error.Code != "unknown_terminal" || r.Error.Field != "origin" {
		t.Errorf("result = %+v, want failed unknown_terminal/origin", r)
	}
}
