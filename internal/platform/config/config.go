// Package config carrega as configurações da API a partir de variáveis de ambiente.
package config

import (
	"errors"
	"fmt"
	"os"
	"time"
)

const (
	defaultHTTPAddr      = ":8080"
	defaultDriverMinRest = 8 * time.Hour
)

type Config struct {
	DatabaseURL   string
	HTTPAddr      string
	DriverMinRest time.Duration
}

// Load lê DATABASE_URL (obrigatória), HTTP_ADDR (padrão ":8080") e
// DRIVER_MIN_REST (duração Go, padrão "8h", precisa ser positiva).
func Load() (Config, error) {
	cfg := Config{
		DatabaseURL:   os.Getenv("DATABASE_URL"),
		HTTPAddr:      HTTPAddr(),
		DriverMinRest: defaultDriverMinRest,
	}

	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("config: DATABASE_URL is required")
	}
	if raw := os.Getenv("DRIVER_MIN_REST"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return Config{}, fmt.Errorf("config: DRIVER_MIN_REST must be a Go duration (e.g. 8h): %w", err)
		}
		if d <= 0 {
			return Config{}, fmt.Errorf("config: DRIVER_MIN_REST must be positive, got %s", d)
		}
		cfg.DriverMinRest = d
	}

	return cfg, nil
}

// HTTPAddr lê HTTP_ADDR (padrão ":8080"). O healthcheck usa só este valor,
// sem exigir DATABASE_URL.
func HTTPAddr() string {
	if addr := os.Getenv("HTTP_ADDR"); addr != "" {
		return addr
	}
	return defaultHTTPAddr
}
