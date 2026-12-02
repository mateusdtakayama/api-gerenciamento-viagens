// Command api é o ponto de entrada do serviço de escala de viagens.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // fusos embutidos: o binário não depende da tzdata do sistema

	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/dispatch"
	"mplan/internal/kernel"
	"mplan/internal/legacysync"
	"mplan/internal/platform/apidocs"
	"mplan/internal/platform/clock"
	"mplan/internal/platform/config"
	"mplan/internal/platform/db"
	"mplan/internal/platform/health"
	"mplan/internal/platform/reqlog"
	"mplan/internal/schedule"
)

const (
	dbConnectTimeout = 30 * time.Second
	shutdownTimeout  = 10 * time.Second
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "consulta GET /healthz da API em HTTP_ADDR e sai (0 = saudável); usado pelo healthcheck do compose")
	flag.Parse()
	if *healthcheck {
		if err := runHealthcheck(config.HTTPAddr()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	slog.SetDefault(slog.New(reqlog.NewHandler(slog.NewJSONHandler(os.Stdout, nil))))

	if err := run(); err != nil {
		slog.Error("api: fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	connectCtx, cancel := context.WithTimeout(ctx, dbConnectTimeout)
	defer cancel()
	pool, err := db.Open(connectCtx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool); err != nil {
		return err
	}
	zones, err := loadZones(ctx, pool)
	if err != nil {
		return err
	}

	mux := http.NewServeMux()
	for _, r := range routes(pool, cfg.DriverMinRest, zones) {
		mux.Handle(r.pattern, r.handler)
	}
	mux.Handle("GET /docs", apidocs.UI())
	mux.Handle("GET /docs/openapi.yaml", apidocs.Spec())

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           reqlog.Middleware(mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		slog.Info("api: listening", "addr", cfg.HTTPAddr, "driver_min_rest", cfg.DriverMinRest.String())
		serveErr <- srv.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("api: serve: %w", err)
		}
		return nil
	case <-ctx.Done():
		slog.Info("api: shutting down")
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancelShutdown()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("api: shutdown: %w", err)
	}
	return nil
}

// loadZones lê os fusos dos terminais uma vez, depois das migrations. Um fuso
// vazio, "Local" ou que o Go não carrega impede a API de subir; o erro cita o
// terminal.
func loadZones(ctx context.Context, pool *pgxpool.Pool) (kernel.Zones, error) {
	tzByCode, err := db.TerminalZones(ctx, pool)
	if err != nil {
		return kernel.Zones{}, err
	}
	zones, err := kernel.NewZones(tzByCode)
	if err != nil {
		return kernel.Zones{}, fmt.Errorf("api: load timezones: %w", err)
	}
	slog.Info("api: timezones loaded", "terminals", len(tzByCode))
	return zones, nil
}

type route struct {
	pattern string
	handler http.Handler
}

// routes são as rotas da API documentadas em docs/openapi.yaml. O teste
// routes_test.go compara as duas listas, para a spec não desatualizar.
func routes(pool *pgxpool.Pool, minRest time.Duration, zones kernel.Zones) []route {
	return []route{
		{"GET /healthz", health.Handler(pool)},
		{"POST /sync/trips", legacysync.Handler(pool, zones, minRest)},
		{"POST /trips/{id}/allocate", dispatch.AllocateHandler(pool, minRest)},
		{"POST /trips/{id}/cancel", dispatch.CancelHandler(pool)},
		{"GET /garages/{code}/daily-schedule", schedule.DailyHandler(pool, zones)},
		{"GET /garages/{code}/export", schedule.ExportHandler(pool, zones, clock.System{})},
	}
}
