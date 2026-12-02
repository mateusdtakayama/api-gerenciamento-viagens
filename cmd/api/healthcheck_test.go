package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthURL(t *testing.T) {
	tests := []struct{ addr, want string }{
		{":8080", "http://127.0.0.1:8080/healthz"},
		{"0.0.0.0:9000", "http://127.0.0.1:9000/healthz"},
		{"[::]:9000", "http://127.0.0.1:9000/healthz"},
		{"localhost:8081", "http://localhost:8081/healthz"},
		{"[::1]:8080", "http://[::1]:8080/healthz"},
	}
	for _, tt := range tests {
		got, err := healthURL(tt.addr)
		if err != nil || got != tt.want {
			t.Errorf("healthURL(%q) = %q, %v; want %q", tt.addr, got, err, tt.want)
		}
	}
	if _, err := healthURL("8080"); err == nil {
		t.Error(`healthURL("8080"): want erro (sem ":")`)
	}
}

func TestProbe(t *testing.T) {
	for _, tc := range []struct {
		status int
		ok     bool
	}{{http.StatusOK, true}, {http.StatusServiceUnavailable, false}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/healthz" {
				t.Errorf("path = %s, want /healthz", r.URL.Path)
			}
			w.WriteHeader(tc.status)
		}))
		err := probe(context.Background(), srv.URL+"/healthz")
		srv.Close()
		if (err == nil) != tc.ok {
			t.Errorf("status %d: err = %v, want ok = %v", tc.status, err, tc.ok)
		}
	}
}

func TestRunHealthcheck_NoServer(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	addr := strings.TrimPrefix(srv.URL, "http://")
	srv.Close() // porta livre: ninguém responde
	if err := runHealthcheck(addr); err == nil {
		t.Errorf("runHealthcheck(%s) = nil, want erro", addr)
	}
}
