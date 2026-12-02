package dispatch

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/kernel"
	"mplan/internal/platform/testdb"
)

// postCancel chama POST /trips/{id}/cancel via ServeMux, para que
// r.PathValue("id") funcione como na API.
func postCancel(t *testing.T, g *pgxpool.Pool, id string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("POST /trips/{id}/cancel", CancelHandler(g))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/trips/"+id+"/cancel", nil))
	return rec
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
	if got["external_id"] != "V1" || got["status"] != "cancelled" {
		t.Fatalf("body = %v, want external_id V1 and status cancelled", got)
	}
	return got
}

func assertNoReleased(t *testing.T, got map[string]any) {
	t.Helper()
	if _, ok := got["allocation_released"]; ok {
		t.Fatalf("allocation_released should be omitted; body = %v", got)
	}
}

func TestHandler_AllocatedTrip(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTripAt(t, g, "V1", day)
	mustAllocateTrip(t, g, trip)

	got := decodeOK(t, postCancel(t, g, "V1"))
	if got["allocation_released"] != true {
		t.Fatalf("allocation_released = %v, want true", got["allocation_released"])
	}
	if s := reload(t, g, trip).Status; s != kernel.StatusCancelled {
		t.Errorf("status = %s, want cancelled", s)
	}
	if n := countTripAllocations(t, g, trip); n != 0 {
		t.Errorf("allocations = %d, want 0", n)
	}
}

func TestHandler_UnallocatedTrip(t *testing.T) {
	g := testdb.Pool(t)
	createTripAt(t, g, "V1", day)

	assertNoReleased(t, decodeOK(t, postCancel(t, g, "V1")))
}

func TestHandler_SecondCallIsNoOp(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTripAt(t, g, "V1", day)
	mustAllocateTrip(t, g, trip)
	decodeOK(t, postCancel(t, g, "V1"))
	first := reload(t, g, trip)

	assertNoReleased(t, decodeOK(t, postCancel(t, g, "V1")))
	if got := reload(t, g, trip); !got.UpdatedAt.Equal(first.UpdatedAt) {
		t.Errorf("updated_at = %v, want unchanged %v", got.UpdatedAt, first.UpdatedAt)
	}
}

func TestHandler_NotFound(t *testing.T) {
	g := testdb.Pool(t)

	rec := postCancel(t, g, "NOPE")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body = %s", rec.Code, rec.Body.String())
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
	if body.Error.Code != "trip_not_found" || body.Error.Message == "" {
		t.Fatalf("error = %+v, want trip_not_found with message", body.Error)
	}
}

func TestHandler_KeepsSourceUpdatedAt(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTripAt(t, g, "V1", day)

	decodeOK(t, postCancel(t, g, "V1"))
	if got := reload(t, g, trip).SourceUpdatedAt; !got.Equal(sourceUpdatedAt) {
		t.Errorf("source_updated_at = %v, want %v", got, sourceUpdatedAt)
	}
}

func TestHandler_FreesDriverAndVehicle(t *testing.T) {
	g := testdb.Pool(t)
	trip := createTripAt(t, g, "V1", day)
	other := createTripAt(t, g, "V2", day)
	mustAllocateTrip(t, g, trip)

	decodeOK(t, postCancel(t, g, "V1"))
	if err := insertAllocationRow(t, g, other, "12345", "40512"); err != nil {
		t.Fatalf("allocation after cancel: %v", err)
	}
}
