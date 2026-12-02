package apidocs

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mplan/docs"
)

func TestUI(t *testing.T) {
	rec := httptest.NewRecorder()
	UI().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/docs", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if !strings.Contains(rec.Body.String(), `url: "/docs/openapi.yaml"`) {
		t.Error("a página não aponta para /docs/openapi.yaml")
	}
}

func TestSpec(t *testing.T) {
	rec := httptest.NewRecorder()
	Spec().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/docs/openapi.yaml", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/yaml" {
		t.Errorf("Content-Type = %q", ct)
	}
	if len(docs.OpenAPI) == 0 || !bytes.Equal(rec.Body.Bytes(), docs.OpenAPI) {
		t.Error("o corpo não é a spec embutida")
	}
}
