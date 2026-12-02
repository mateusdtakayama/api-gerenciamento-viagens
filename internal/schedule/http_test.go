package schedule

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"mplan/internal/platform/httpx"
	"mplan/internal/schedule/domain"
)

// toHTTP é a única tradução de erro de domínio da escala; o resto vira 500.
func TestToHTTP(t *testing.T) {
	err := toHTTP(fmt.Errorf("%w: GARX", domain.ErrGarageNotFound), "GARX")
	var he *httpx.Error
	if !errors.As(err, &he) || he.Status != http.StatusNotFound || he.Code != "garage_not_found" ||
		he.Message != `garage "GARX" not found` {
		t.Errorf("garage not found → %v, want 404 garage_not_found", err)
	}

	other := errors.New("db down")
	if got := toHTTP(other, "GAR01"); got != other {
		t.Errorf("erro de infraestrutura → %v, want o mesmo erro", got)
	}
}
