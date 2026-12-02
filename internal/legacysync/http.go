package legacysync

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mplan/internal/dispatch"
	"mplan/internal/kernel"
	"mplan/internal/legacysync/domain"
	"mplan/internal/platform/httpx"
)

const maxBatch = 1000

var (
	errEmptyBatch    = &httpx.Error{Status: http.StatusUnprocessableEntity, Code: "empty_batch", Message: "trips must contain at least one item"}
	errBatchTooLarge = &httpx.Error{Status: http.StatusUnprocessableEntity, Code: "batch_too_large", Message: "trips must contain at most 1000 items"}
)

type syncRequest struct {
	Trips []domain.TripInput `json:"trips"`
}

type summary struct {
	Received     int `json:"received"`
	Created      int `json:"created"`
	Updated      int `json:"updated"`
	Unchanged    int `json:"unchanged"`
	IgnoredStale int `json:"ignored_stale"`
	Failed       int `json:"failed"`
}

type result struct {
	Index              int        `json:"index"`
	ExternalID         string     `json:"external_id"`
	Status             string     `json:"status"`
	Reactivated        bool       `json:"reactivated,omitempty"`
	AllocationReleased bool       `json:"allocation_released,omitempty"`
	ReleaseReason      *reasonDTO `json:"release_reason,omitempty"`
	// Error é o primeiro de Errors, mantido para os clientes que leem só ele.
	Error  *itemErrorDTO  `json:"error,omitempty"`
	Errors []itemErrorDTO `json:"errors,omitempty"`
}

// reasonDTO diz por que a alocação foi liberada, com os codes da alocação.
type reasonDTO struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// itemErrorDTO é o erro do item na resposta, na ordem de sempre: code,
// message, field.
type itemErrorDTO struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
}

type batchResponse struct {
	Summary summary  `json:"summary"`
	Results []result `json:"results"`
}

// itemErrorTable é o único lugar que liga uma regra do item ao code da
// resposta.
var itemErrorTable = []struct {
	rule error
	code string
}{
	{domain.ErrInvalidField, "invalid_field"},
	{domain.ErrInvalidLocalTime, "invalid_local_time"},
	{domain.ErrUnknownTerminal, "unknown_terminal"},
	{domain.ErrUnknownGarage, "unknown_garage"},
	{domain.ErrInvalidInterval, "invalid_interval"},
}

var errUnexpected = &itemErrorDTO{Code: "internal_error", Message: "unexpected error"}

// toItemError traduz o erro de domínio do item. Uma regra fora da tabela é um
// erro de programação: sai como internal_error, sem expor a mensagem.
func toItemError(ie *domain.ItemError) *itemErrorDTO {
	if ie == nil {
		return nil
	}
	for _, e := range itemErrorTable {
		if errors.Is(ie, e.rule) {
			return &itemErrorDTO{Code: e.code, Message: ie.Message, Field: ie.Field}
		}
	}
	slog.Error("legacysync: item error without code", "rule", ie.Rule, "message", ie.Message)
	return errUnexpected
}

// toReason traduz o motivo da liberação. Uma regra de dispatch sai com o code
// da própria alocação; o cancelamento pelo legado sai como trip_cancelled.
func toReason(reason error) *reasonDTO {
	if reason == nil {
		return nil
	}
	if errors.Is(reason, domain.ErrReleasedByCancellation) {
		return &reasonDTO{Code: "trip_cancelled", Message: reason.Error()}
	}
	if code, ok := dispatch.ErrorCode(reason); ok {
		return &reasonDTO{Code: code, Message: reason.Error()}
	}
	slog.Error("legacysync: release reason without code", "reason", reason)
	return &reasonDTO{Code: errUnexpected.Code, Message: errUnexpected.Message}
}

// Handler atende POST /sync/trips.
// zones são os fusos dos terminais, carregados na subida da API. minRest é o
// descanso mínimo do motorista, usado ao revalidar a alocação.
func Handler(pool *pgxpool.Pool, zones kernel.Zones, minRest time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req syncRequest
		if err := httpx.DecodeJSON(r, &req); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		switch {
		case len(req.Trips) == 0:
			httpx.WriteError(w, r, errEmptyBatch)
			return
		case len(req.Trips) > maxBatch:
			httpx.WriteError(w, r, errBatchTooLarge)
			return
		}

		refs, err := loadReferences(r.Context(), pool, zones)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}

		resp := batchResponse{
			Summary: summary{Received: len(req.Trips)},
			Results: make([]result, len(req.Trips)),
		}
		ctx := r.Context()
		for i, in := range req.Trips {
			// Cliente desconectou: os itens restantes falhariam um a um com
			// internal_error, e não há mais quem leia a resposta.
			if err := ctx.Err(); err != nil {
				slog.WarnContext(ctx, "legacysync: request cancelled, aborting batch", "processed", i, "received", len(req.Trips), "err", err)
				return
			}
			out, errs := process(ctx, pool, refs, minRest, i, in)
			res := result{
				Index: i, ExternalID: in.ExternalID, Status: out.Status,
				Reactivated: out.Reactivated, AllocationReleased: out.AllocationReleased,
				ReleaseReason: toReason(out.ReleaseReason), Errors: errs,
			}
			if len(errs) > 0 {
				res.Error = &errs[0]
			}
			resp.Results[i] = res
			switch out.Status {
			case StatusCreated:
				resp.Summary.Created++
			case StatusUpdated:
				resp.Summary.Updated++
			case StatusUnchanged:
				resp.Summary.Unchanged++
			case StatusIgnoredStale:
				resp.Summary.IgnoredStale++
			case StatusFailed:
				resp.Summary.Failed++
			}
		}
		httpx.WriteJSON(w, http.StatusOK, resp)
	})
}

// process loga o erro de infraestrutura e expõe ao cliente só internal_error.
func process(ctx context.Context, pool *pgxpool.Pool, refs domain.References, minRest time.Duration, index int, in domain.TripInput) (Outcome, []itemErrorDTO) {
	out, err := SyncItem(ctx, pool, refs, in, minRest)
	if err != nil {
		slog.ErrorContext(ctx, "legacysync: apply", "index", index, "external_id", in.ExternalID, "err", err)
		return Outcome{Status: StatusFailed}, []itemErrorDTO{*errUnexpected}
	}
	if len(out.Errs) == 0 {
		return out, nil
	}
	out.Status = StatusFailed
	errs := make([]itemErrorDTO, len(out.Errs))
	for i, ie := range out.Errs {
		errs[i] = *toItemError(ie)
	}
	return out, errs
}
