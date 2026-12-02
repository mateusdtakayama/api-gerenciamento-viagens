package dispatch

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/platform/testdb"
)

// postAllocate envia o corpo para POST /trips/{id}/allocate via ServeMux,
// para que r.PathValue("id") funcione como na API.
func postAllocate(t *testing.T, g *pgxpool.Pool, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("POST /trips/{id}/allocate", AllocateHandler(g, 8*time.Hour))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/trips/"+id+"/allocate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(rec, req)
	return rec
}

func assertErrorResponse(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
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
	if body.Error.Code != code {
		t.Fatalf("error.code = %q, want %q; body = %s", body.Error.Code, code, rec.Body.String())
	}
	if body.Error.Message == "" {
		t.Fatalf("error.message is empty; body = %s", rec.Body.String())
	}
}

func decodeObject(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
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

const validBody = `{"driver_registration":"12345","vehicle_prefix":"40512"}`

func TestHandler_InvalidJSON(t *testing.T) {
	g := testdb.Pool(t)
	createTrip(t, g, "V1", day, day.Add(4*time.Hour))

	for name, body := range map[string]string{
		"malformed":     `{"driver_registration":`,
		"empty":         ``,
		"unknown field": `{"driver_registration":"12345","vehicle_prefix":"40512","extra":1}`,
	} {
		t.Run(name, func(t *testing.T) {
			assertErrorResponse(t, postAllocate(t, g, "V1", body), http.StatusBadRequest, "invalid_json")
		})
	}
}

func TestHandler_InvalidFieldDoesNotTouchDB(t *testing.T) {
	g := testdb.Pool(t)

	// A viagem não existe: se o banco fosse consultado, a resposta seria 404.
	rec := postAllocate(t, g, "NOPE", `{"driver_registration":"12a","vehicle_prefix":"40512"}`)
	assertErrorResponse(t, rec, http.StatusUnprocessableEntity, "invalid_field")
	if !strings.Contains(rec.Body.String(), "driver_registration") {
		t.Fatalf("message should cite the field; body = %s", rec.Body.String())
	}
}

func TestHandler_BusinessErrors(t *testing.T) {
	g := testdb.Pool(t)
	createTrip(t, g, "V1", day, day.Add(4*time.Hour))
	other := createTrip(t, g, "V2", day.Add(time.Hour), day.Add(5*time.Hour))
	seedAllocation(t, g, other, "12345", "40513")
	cancelled := createTrip(t, g, "VC", day.Add(48*time.Hour), day.Add(52*time.Hour))
	testdb.Exec(t, g, `UPDATE trips SET status = 'cancelled' WHERE id = $1`, cancelled.ID)

	tests := []struct {
		name, id, body string
		status         int
		code           string
	}{
		{"not found", "NOPE", validBody, http.StatusNotFound, "trip_not_found"},
		{"cancelled", "VC", validBody, http.StatusConflict, "trip_cancelled"},
		{"driver overlap", "V1", validBody, http.StatusConflict, "driver_overlap"},
		{"unknown driver", "V1", `{"driver_registration":"999","vehicle_prefix":"40512"}`, http.StatusUnprocessableEntity, "unknown_driver"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertErrorResponse(t, postAllocate(t, g, tc.id, tc.body), tc.status, tc.code)
		})
	}

	rec := postAllocate(t, g, "V1", validBody)
	if !strings.Contains(rec.Body.String(), "V2") {
		t.Fatalf("conflict message should cite V2; body = %s", rec.Body.String())
	}
}

func TestHandler_Success(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTrip(t, g, "V1", day, day.Add(4*time.Hour))

	got := decodeObject(t, postAllocate(t, g, "V1", validBody))
	want := map[string]any{"external_id": "V1", "driver_registration": "12345", "vehicle_prefix": "40512"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	if _, ok := got["replaced"]; ok {
		t.Errorf("replaced should be omitted; got %v", got)
	}
	assertAllocation(t, allocationOf(t, g, trip), trip, "12345", "40512")
}

func TestHandler_Replacement(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTrip(t, g, "V1", day, day.Add(4*time.Hour))
	seedAllocation(t, g, trip, "12345", "40513")

	got := decodeObject(t, postAllocate(t, g, "V1", validBody))
	if got["replaced"] != true {
		t.Fatalf("replaced = %v, want true; body = %v", got["replaced"], got)
	}
	assertAllocation(t, allocationOf(t, g, trip), trip, "12345", "40512")
}

func TestHandler_SamePairOmitsReplaced(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTrip(t, g, "V1", day, day.Add(4*time.Hour))
	seedAllocation(t, g, trip, "12345", "40512")

	got := decodeObject(t, postAllocate(t, g, "V1", validBody))
	if _, ok := got["replaced"]; ok {
		t.Fatalf("replaced should be omitted; got %v", got)
	}
}

// O corpo completo das respostas com lista: errors no 422, violations no 409;
// sem lista nos outros erros.
func TestHandler_ErrorLists(t *testing.T) {
	g := testdb.Pool(t)
	createTrip(t, g, "V1", day, day.Add(4*time.Hour))
	seedAllocation(t, g, createTrip(t, g, "DOVER", day.Add(2*time.Hour), day.Add(6*time.Hour)), "12345", "40513")
	seedAllocation(t, g, createTrip(t, g, "VOVER", day.Add(-time.Hour), day.Add(time.Hour)), "23456", "40512")
	cancelled := createTrip(t, g, "VC", day.Add(48*time.Hour), day.Add(52*time.Hour))
	testdb.Exec(t, g, `UPDATE trips SET status = 'cancelled' WHERE id = $1`, cancelled.ID)

	tests := []struct {
		name, id, body string
		status         int
		want           string
	}{
		{"dois campos inválidos, sem consultar o banco", "NOPE", `{"driver_registration":"12a","vehicle_prefix":""}`, http.StatusUnprocessableEntity,
			`{"error":{"code":"invalid_field","message":"driver_registration must have 1 to 8 digits"},"errors":[` +
				`{"code":"invalid_field","message":"driver_registration must have 1 to 8 digits","field":"driver_registration"},` +
				`{"code":"invalid_field","message":"vehicle_prefix must not be empty","field":"vehicle_prefix"}]}`},
		{"motorista inexistente e veículo de outra garagem", "V1", `{"driver_registration":"99999","vehicle_prefix":"50601"}`, http.StatusUnprocessableEntity,
			`{"error":{"code":"unknown_driver","message":"driver 99999 not found"},"errors":[` +
				`{"code":"unknown_driver","message":"driver 99999 not found","field":"driver_registration"},` +
				`{"code":"vehicle_garage_mismatch","message":"vehicle 50601 belongs to garage GAR02, trip belongs to GAR01","field":"vehicle_prefix"}]}`},
		{"só o veículo inexistente", "V1", `{"driver_registration":"23456","vehicle_prefix":"ZZZ"}`, http.StatusUnprocessableEntity,
			`{"error":{"code":"unknown_vehicle","message":"vehicle ZZZ not found"},"errors":[` +
				`{"code":"unknown_vehicle","message":"vehicle ZZZ not found","field":"vehicle_prefix"}]}`},
		{"422 antes de 409: motorista de outra garagem e veículo sobreposto", "V1", `{"driver_registration":"34567","vehicle_prefix":"40512"}`, http.StatusUnprocessableEntity,
			`{"error":{"code":"driver_garage_mismatch","message":"driver 34567 belongs to garage GAR02, trip belongs to GAR01"},"errors":[` +
				`{"code":"driver_garage_mismatch","message":"driver 34567 belongs to garage GAR02, trip belongs to GAR01","field":"driver_registration"}]}`},
		{"duas violações", "V1", validBody, http.StatusConflict,
			`{"error":{"code":"driver_overlap","message":"driver is already allocated to overlapping trip DOVER"},"violations":[` +
				`{"code":"driver_overlap","message":"driver is already allocated to overlapping trip DOVER","conflicting_trip":"DOVER"},` +
				`{"code":"vehicle_overlap","message":"vehicle is already allocated to overlapping trip VOVER","conflicting_trip":"VOVER"}]}`},
		{"viagem cancelada, sem violations", "VC", validBody, http.StatusConflict,
			`{"error":{"code":"trip_cancelled","message":"trip VC is cancelled"}}`},
		{"viagem inexistente, sem errors", "NOPE", validBody, http.StatusNotFound,
			`{"error":{"code":"trip_not_found","message":"trip NOPE not found"}}`},
		{"JSON inválido, sem errors", "V1", `{`, http.StatusBadRequest,
			`{"error":{"code":"invalid_json","message":"unexpected EOF"}}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := postAllocate(t, g, tc.id, tc.body)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tc.status, rec.Body.String())
			}
			if got := strings.TrimSpace(rec.Body.String()); got != tc.want {
				t.Errorf("body =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}
