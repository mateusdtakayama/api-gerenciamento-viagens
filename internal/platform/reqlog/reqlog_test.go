package reqlog

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"mplan/internal/platform/httpx"
)

// serve monta mux → Middleware, com o log em JSON num buffer, e devolve a
// resposta e as linhas de log.
func serve(t *testing.T, h http.HandlerFunc, reqID string) (*httptest.ResponseRecorder, []map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(NewHandler(slog.NewJSONHandler(&buf, nil))))
	t.Cleanup(func() { slog.SetDefault(prev) })

	mux := http.NewServeMux()
	mux.Handle("POST /trips/{id}/allocate", h)
	req := httptest.NewRequest(http.MethodPost, "/trips/V1/allocate", nil)
	if reqID != "" {
		req.Header.Set(Header, reqID)
	}
	rec := httptest.NewRecorder()
	Middleware(mux).ServeHTTP(rec, req)

	var lines []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("log não é JSON: %q", l)
		}
		lines = append(lines, m)
	}
	return rec, lines
}

func TestMiddleware_LogsRequestAndPropagatesID(t *testing.T) {
	h := func(w http.ResponseWriter, r *http.Request) {
		slog.WarnContext(r.Context(), "db: retrying transaction")
		w.WriteHeader(http.StatusConflict)
	}
	rec, lines := serve(t, h, "abc-123")

	if got := rec.Header().Get(Header); got != "abc-123" {
		t.Errorf("header %s = %q, want abc-123", Header, got)
	}
	if len(lines) != 2 {
		t.Fatalf("linhas de log = %d, want 2: %v", len(lines), lines)
	}
	if lines[0]["msg"] != "db: retrying transaction" || lines[0]["request_id"] != "abc-123" {
		t.Errorf("log do handler = %v, want request_id abc-123", lines[0])
	}
	req := lines[1]
	want := map[string]any{"msg": "http: request", "method": "POST", "route": "POST /trips/{id}/allocate",
		"path": "/trips/V1/allocate", "status": float64(409), "request_id": "abc-123"}
	for k, v := range want {
		if req[k] != v {
			t.Errorf("log da requisição: %s = %v, want %v", k, req[k], v)
		}
	}
	if _, ok := req["duration_ms"]; !ok {
		t.Error("log da requisição sem duration_ms")
	}
}

func TestMiddleware_StatusDefaultsTo200(t *testing.T) {
	_, lines := serve(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) }, "")
	if lines[0]["status"] != float64(200) {
		t.Errorf("status = %v, want 200", lines[0]["status"])
	}
}

func TestMiddleware_GeneratesIDWhenInvalid(t *testing.T) {
	generated := regexp.MustCompile(`^[0-9a-f]{16}$`)
	for _, in := range []string{"", "tem espaço", strings.Repeat("a", 65), "quebra\nlinha", `"aspas"`} {
		rec, lines := serve(t, func(w http.ResponseWriter, r *http.Request) {}, in)
		got := rec.Header().Get(Header)
		if !generated.MatchString(got) {
			t.Errorf("X-Request-Id %q: header = %q, want id gerado", in, got)
		}
		if lines[0]["request_id"] != got {
			t.Errorf("X-Request-Id %q: log request_id = %v, want %q", in, lines[0]["request_id"], got)
		}
	}
}

func TestValidID(t *testing.T) {
	for in, want := range map[string]bool{
		"a": true, "A-b_c.9": true, strings.Repeat("x", 64): true,
		"": false, strings.Repeat("x", 65): false, "a b": false, "é": false, "a/b": false,
	} {
		if got := validID(in); got != want {
			t.Errorf("validID(%q) = %v, want %v", in, got, want)
		}
	}
}

// Fora de uma requisição, o Handler não acrescenta nada.
func TestHandler_WithoutRequest(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil))).With("component", "x").WithGroup("g")
	logger.Info("startup", "k", 1)
	if strings.Contains(buf.String(), "request_id") || !strings.Contains(buf.String(), `"component":"x"`) {
		t.Errorf("log = %s", buf.String())
	}
}

// O log de um 500 (httpx.WriteError) sai com o request id da requisição.
func TestMiddleware_UnhandledErrorLogHasID(t *testing.T) {
	h := func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteError(w, r, errors.New("connection refused"))
	}
	rec, lines := serve(t, h, "req-500")
	if rec.Code != http.StatusInternalServerError || len(lines) != 2 {
		t.Fatalf("status = %d, logs = %v", rec.Code, lines)
	}
	if lines[0]["msg"] != "httpx: unhandled error" || lines[0]["request_id"] != "req-500" {
		t.Errorf("log do erro = %v, want request_id req-500", lines[0])
	}
}
