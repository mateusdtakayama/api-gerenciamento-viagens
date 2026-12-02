// Package health expõe o endpoint de liveness/readiness da API.
package health

import (
	"context"
	"net/http"
	"time"

	"mplan/internal/platform/httpx"
)

const pingTimeout = 2 * time.Second

type Pinger interface {
	Ping(ctx context.Context) error
}

var errDBUnavailable = &httpx.Error{Status: http.StatusServiceUnavailable, Code: "db_unavailable", Message: "database is not reachable"}

func Handler(p Pinger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), pingTimeout)
		defer cancel()

		if err := p.Ping(ctx); err != nil {
			httpx.WriteError(w, r, errDBUnavailable)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
}
