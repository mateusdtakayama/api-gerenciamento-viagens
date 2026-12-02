package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    Config
		wantErr string
	}{
		{
			name: "defaults when only DATABASE_URL is set",
			env:  map[string]string{"DATABASE_URL": "postgres://x"},
			want: Config{DatabaseURL: "postgres://x", HTTPAddr: ":8080", DriverMinRest: 8 * time.Hour},
		},
		{
			name: "explicit values override defaults",
			env:  map[string]string{"DATABASE_URL": "postgres://x", "HTTP_ADDR": ":9090", "DRIVER_MIN_REST": "11h30m"},
			want: Config{DatabaseURL: "postgres://x", HTTPAddr: ":9090", DriverMinRest: 11*time.Hour + 30*time.Minute},
		},
		{
			name:    "missing DATABASE_URL",
			env:     map[string]string{},
			wantErr: "DATABASE_URL",
		},
		{
			name:    "invalid DRIVER_MIN_REST",
			env:     map[string]string{"DATABASE_URL": "postgres://x", "DRIVER_MIN_REST": "eight hours"},
			wantErr: "DRIVER_MIN_REST",
		},
		{
			name:    "zero DRIVER_MIN_REST",
			env:     map[string]string{"DATABASE_URL": "postgres://x", "DRIVER_MIN_REST": "0s"},
			wantErr: "DRIVER_MIN_REST",
		},
		{
			name:    "negative DRIVER_MIN_REST",
			env:     map[string]string{"DATABASE_URL": "postgres://x", "DRIVER_MIN_REST": "-1h"},
			wantErr: "DRIVER_MIN_REST",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, k := range []string{"DATABASE_URL", "HTTP_ADDR", "DRIVER_MIN_REST"} {
				t.Setenv(k, "")
			}
			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			got, err := Load()

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("want error mentioning %q, got %v", tt.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

// O healthcheck lê só HTTP_ADDR: funciona sem DATABASE_URL.
func TestHTTPAddr(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("HTTP_ADDR", "")
	if got := HTTPAddr(); got != ":8080" {
		t.Errorf("HTTPAddr() = %q, want :8080", got)
	}
	t.Setenv("HTTP_ADDR", ":9090")
	if got := HTTPAddr(); got != ":9090" {
		t.Errorf("HTTPAddr() = %q, want :9090", got)
	}
}
