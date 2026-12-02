package schedule

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/kernel"
	"mplan/internal/platform/clock"
	"mplan/internal/platform/httpx"
	"mplan/internal/schedule/domain"
)

type allocationDTO struct {
	DriverRegistration string `json:"driver_registration"`
	VehiclePrefix      string `json:"vehicle_prefix"`
}

// Sem omitempty: allocation sai como null quando a viagem não está alocada.
type tripDTO struct {
	ExternalID  string         `json:"external_id"`
	LineCode    string         `json:"line_code"`
	Origin      string         `json:"origin"`
	Destination string         `json:"destination"`
	Departure   string         `json:"departure"`
	Arrival     string         `json:"arrival"`
	Status      string         `json:"status"`
	Allocation  *allocationDTO `json:"allocation"`
}

type dailyResponse struct {
	GarageCode string    `json:"garage_code"`
	Date       string    `json:"date"`
	Trips      []tripDTO `json:"trips"`
}

// DailyHandler atende GET /garages/{code}/daily-schedule. zones são os fusos
// dos terminais, carregados na subida da API.
func DailyHandler(pool *pgxpool.Pool, zones kernel.Zones) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code, date, trips, err := loadSchedule(r, pool, zones)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}

		// Slice não nulo: sem viagens, o JSON traz [] e nunca null.
		out := make([]tripDTO, 0, len(trips))
		for _, t := range trips {
			dto := tripDTO{
				ExternalID:  t.ExternalID,
				LineCode:    t.LineCode,
				Origin:      t.Origin,
				Destination: t.Destination,
				// Os horários já vêm no fuso de cada terminal; o offset sai do próprio time.
				Departure: t.Departure.Format(time.RFC3339),
				Arrival:   t.Arrival.Format(time.RFC3339),
				Status:    string(t.Status),
			}
			if t.Allocation != nil {
				dto.Allocation = &allocationDTO{
					DriverRegistration: t.Allocation.DriverRegistration,
					VehiclePrefix:      t.Allocation.VehiclePrefix,
				}
			}
			out = append(out, dto)
		}
		httpx.WriteJSON(w, http.StatusOK, dailyResponse{
			GarageCode: code,
			Date:       date.Format(time.DateOnly),
			Trips:      out,
		})
	})
}

// ExportHandler atende GET /garages/{code}/export.
func ExportHandler(pool *pgxpool.Pool, zones kernel.Zones, clk clock.Clock) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code, date, trips, err := loadSchedule(r, pool, zones)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}

		// O arquivo é montado inteiro antes de qualquer header de sucesso.
		body, err := Encode(code, date, clk.Now(), trips)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition",
			fmt.Sprintf(`attachment; filename="escala-%s-%s.txt"`, code, date.Format("20060102")))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	})
}

// loadSchedule é o caminho comum aos dois endpoints: a data é validada antes
// do banco, então 400 vem antes de 404.
func loadSchedule(r *http.Request, pool *pgxpool.Pool, zones kernel.Zones) (string, time.Time, []domain.Trip, error) {
	date, err := parseDateParam(r)
	if err != nil {
		return "", time.Time{}, nil, err
	}
	code := r.PathValue("code")
	trips, err := ForGarageDate(r.Context(), pool, zones, code, date)
	if err != nil {
		return "", time.Time{}, nil, toHTTP(err, code)
	}
	return code, date, trips, nil
}

func parseDateParam(r *http.Request) (time.Time, error) {
	vals := r.URL.Query()["date"]
	if len(vals) != 1 {
		return time.Time{}, invalidDate("query parameter date is required exactly once, expected format AAAA-MM-DD")
	}
	date, err := domain.ParseDate(vals[0])
	if err != nil {
		return time.Time{}, invalidDate(fmt.Sprintf("invalid date %q, expected format AAAA-MM-DD", vals[0]))
	}
	return date, nil
}

func invalidDate(msg string) *httpx.Error {
	return &httpx.Error{Status: http.StatusBadRequest, Code: "invalid_date", Message: msg}
}

// toHTTP traduz o erro de domínio da leitura. Os outros erros seguem como
// estão e viram 500 em httpx.WriteError.
func toHTTP(err error, garage string) error {
	if errors.Is(err, domain.ErrGarageNotFound) {
		return &httpx.Error{Status: http.StatusNotFound, Code: "garage_not_found",
			Message: fmt.Sprintf("garage %q not found", garage)}
	}
	return err
}
