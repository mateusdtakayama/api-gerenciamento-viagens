package dispatch

import (
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/dispatch/domain"
	"mplan/internal/kernel"
	"mplan/internal/platform/httpx"
)

// list diz em que campo da resposta saem todos os problemas do pedido.
type list int

const (
	noList         list = iota
	errorsList          // "errors": problemas do corpo, com o campo
	violationsList      // "violations": regras de conflito, com a viagem
)

type errorRow struct {
	rule   error
	status int
	code   string
	list   list
}

// errorTable é o único lugar que liga uma regra de dispatch a status, code e
// lista da resposta.
var errorTable = []errorRow{
	{domain.ErrTripNotFound, http.StatusNotFound, "trip_not_found", noList},
	{domain.ErrTripCancelled, http.StatusConflict, "trip_cancelled", noList},
	{domain.ErrInvalidField, http.StatusUnprocessableEntity, "invalid_field", errorsList},
	{domain.ErrUnknownDriver, http.StatusUnprocessableEntity, "unknown_driver", errorsList},
	{domain.ErrUnknownVehicle, http.StatusUnprocessableEntity, "unknown_vehicle", errorsList},
	{domain.ErrDriverGarageMismatch, http.StatusUnprocessableEntity, "driver_garage_mismatch", errorsList},
	{domain.ErrVehicleGarageMismatch, http.StatusUnprocessableEntity, "vehicle_garage_mismatch", errorsList},
	{domain.ErrDriverOverlap, http.StatusConflict, "driver_overlap", violationsList},
	{domain.ErrDriverRest, http.StatusConflict, "driver_rest_violation", violationsList},
	{domain.ErrVehicleOverlap, http.StatusConflict, "vehicle_overlap", violationsList},
}

func lookup(de *domain.Error) (errorRow, bool) {
	for _, e := range errorTable {
		if errors.Is(de, e.rule) {
			return e, true
		}
	}
	return errorRow{}, false
}

// ErrorCode devolve o code da regra de um erro de domínio de dispatch (o
// primeiro, se forem vários). É publicado para a borda de outro contexto
// mostrar o motivo de uma liberação (legacysync), com os mesmos codes desta
// API.
func ErrorCode(err error) (string, bool) {
	var de *domain.Error
	if !errors.As(err, &de) {
		return "", false
	}
	row, ok := lookup(de)
	return row.code, ok
}

// toHTTP traduz um erro de domínio pela tabela. error sai com o primeiro
// problema; errors ou violations, com todos. Um erro fora da tabela segue como
// está e vira 500 em httpx.WriteError.
func toHTTP(err error) error {
	var de *domain.Error
	if !errors.As(err, &de) {
		return err
	}
	row, ok := lookup(de)
	if !ok {
		return err
	}
	he := &httpx.Error{Status: row.status, Code: row.code, Message: de.Message}
	switch row.list {
	case errorsList:
		he.Errors = details(err)
	case violationsList:
		he.Violations = details(err)
	}
	return he
}

// details lista os problemas de err: os itens de domain.Errors ou, se err é
// um erro só, ele mesmo.
func details(err error) []httpx.Detail {
	var es domain.Errors
	if !errors.As(err, &es) {
		var de *domain.Error
		errors.As(err, &de)
		es = domain.Errors{de}
	}
	out := make([]httpx.Detail, len(es))
	for i, e := range es {
		row, _ := lookup(e)
		out[i] = httpx.Detail{Code: row.code, Message: e.Message, Field: e.Field, ConflictingTrip: e.ConflictingTrip}
	}
	return out
}

type allocateResponse struct {
	ExternalID         string `json:"external_id"`
	DriverRegistration string `json:"driver_registration"`
	VehiclePrefix      string `json:"vehicle_prefix"`
	Replaced           bool   `json:"replaced,omitempty"`
}

// AllocateHandler atende POST /trips/{id}/allocate.
func AllocateHandler(pool *pgxpool.Pool, minRest time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var a domain.Assignment
		if err := httpx.DecodeJSON(r, &a); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		if err := a.Validate(); err != nil {
			httpx.WriteError(w, r, toHTTP(err))
			return
		}
		res, err := Allocate(r.Context(), pool, r.PathValue("id"), a, minRest)
		if err != nil {
			httpx.WriteError(w, r, toHTTP(err))
			return
		}
		httpx.WriteJSON(w, http.StatusOK, allocateResponse{
			ExternalID:         res.ExternalID,
			DriverRegistration: res.DriverRegistration,
			VehiclePrefix:      res.VehiclePrefix,
			Replaced:           res.Replaced,
		})
	})
}

type cancelResponse struct {
	ExternalID         string            `json:"external_id"`
	Status             kernel.TripStatus `json:"status"`
	AllocationReleased bool              `json:"allocation_released,omitempty"`
}

// CancelHandler atende POST /trips/{id}/cancel.
func CancelHandler(pool *pgxpool.Pool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res, err := Cancel(r.Context(), pool, r.PathValue("id"))
		if err != nil {
			httpx.WriteError(w, r, toHTTP(err))
			return
		}
		httpx.WriteJSON(w, http.StatusOK, cancelResponse{
			ExternalID:         res.ExternalID,
			Status:             kernel.StatusCancelled,
			AllocationReleased: res.AllocationReleased,
		})
	})
}
