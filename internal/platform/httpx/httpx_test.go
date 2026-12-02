package httpx

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWriteJSON(t *testing.T) {
	rec := httptest.NewRecorder()

	WriteJSON(rec, http.StatusCreated, map[string]string{"status": "ok"})

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("content-type = %q", ct)
	}
	if body := strings.TrimSpace(rec.Body.String()); body != `{"status":"ok"}` {
		t.Fatalf("body = %s", body)
	}
}

func TestWriteError(t *testing.T) {
	rec := httptest.NewRecorder()

	WriteError(rec, httptest.NewRequest(http.MethodGet, "/", nil), &Error{Status: http.StatusConflict, Code: "driver_overlap", Message: "driver busy"})

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec.Code)
	}
	var got struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if got.Error.Code != "driver_overlap" || got.Error.Message != "driver busy" {
		t.Fatalf("got %+v", got)
	}
}

func TestWriteErrorLists(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteError(rec, httptest.NewRequest(http.MethodGet, "/", nil), &Error{Status: http.StatusConflict, Code: "a", Message: "m",
		Violations: []Detail{{Code: "a", Message: "m", ConflictingTrip: "V1"}, {Code: "b", Message: "n"}}})
	want := `{"error":{"code":"a","message":"m"},"violations":[{"code":"a","message":"m","conflicting_trip":"V1"},{"code":"b","message":"n"}]}`
	if body := strings.TrimSpace(rec.Body.String()); body != want {
		t.Fatalf("body = %s\nwant   %s", body, want)
	}

	rec = httptest.NewRecorder()
	WriteError(rec, httptest.NewRequest(http.MethodGet, "/", nil), &Error{Status: http.StatusUnprocessableEntity, Code: "a", Message: "m",
		Errors: []Detail{{Code: "a", Message: "m", Field: "f"}}})
	want = `{"error":{"code":"a","message":"m"},"errors":[{"code":"a","message":"m","field":"f"}]}`
	if body := strings.TrimSpace(rec.Body.String()); body != want {
		t.Fatalf("body = %s\nwant   %s", body, want)
	}

	rec = httptest.NewRecorder()
	WriteError(rec, httptest.NewRequest(http.MethodGet, "/", nil), &Error{Status: http.StatusNotFound, Code: "a", Message: "m"})
	if body := strings.TrimSpace(rec.Body.String()); body != `{"error":{"code":"a","message":"m"}}` {
		t.Fatalf("sem lista, errors e violations ficam fora: %s", body)
	}
}

func TestWriteErrorHidesUnknownErrors(t *testing.T) {
	rec := httptest.NewRecorder()

	WriteError(rec, httptest.NewRequest(http.MethodGet, "/", nil), errors.New("pq: connection refused at 10.0.0.1"))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"code":"internal_error"`) || strings.Contains(body, "10.0.0.1") {
		t.Fatalf("body leaks or lacks code: %s", body)
	}
}

func TestDecodeJSON(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}

	tests := []struct {
		name    string
		body    string
		wantErr bool
		wantMsg string
		want    string
	}{
		{name: "valid", body: `{"name":"bsb"}`, want: "bsb"},
		{name: "malformed", body: `{"name":`, wantErr: true},
		{name: "unknown field", body: `{"name":"bsb","extra":1}`, wantErr: true},
		{name: "empty body", body: ``, wantErr: true},
		{name: "two values", body: `{"name":"a"}{"name":"b"}`, wantErr: true},
		{name: "wrong type", body: `{"name":42}`, wantErr: true},
		{name: "too large", body: `{"name":"` + strings.Repeat("x", maxBodyBytes) + `"}`, wantErr: true, wantMsg: "exceeds 1048576 bytes"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tt.body))
			var got payload

			err := DecodeJSON(req, &got)

			if tt.wantErr {
				if !errors.Is(err, ErrInvalidJSON) {
					t.Fatalf("want ErrInvalidJSON, got %v", err)
				}
				var he *Error
				if !errors.As(err, &he) || he.Status != http.StatusBadRequest || he.Code != "invalid_json" {
					t.Fatalf("want 400 invalid_json *Error, got %#v", err)
				}
				if tt.wantMsg != "" && !strings.Contains(he.Message, tt.wantMsg) {
					t.Fatalf("Message = %q, want conter %q", he.Message, tt.wantMsg)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Name != tt.want {
				t.Fatalf("got %q, want %q", got.Name, tt.want)
			}
		})
	}
}
