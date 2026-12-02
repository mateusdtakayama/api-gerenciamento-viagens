package db_test

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"mplan/internal/platform/db"
)

func closedPortDSN(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return fmt.Sprintf("postgres://u:p@%s/x?sslmode=disable&connect_timeout=1", addr)
}

// O pool não pode falhar na criação por falta de banco: se falhasse, Open
// desistiria na primeira tentativa ("db: open") em vez de tentar até o ctx expirar.
func TestOpenRetriesUntilContextExpires(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	start := time.Now()
	g, err := db.Open(ctx, closedPortDSN(t))
	if err == nil {
		t.Fatalf("Open() = %v, want error", g)
	}
	if !strings.Contains(err.Error(), "database not reachable") {
		t.Fatalf("err = %v, want o erro do loop de retry", err)
	}
	if elapsed := time.Since(start); elapsed < time.Second {
		t.Fatalf("Open desistiu em %s, deveria tentar até o ctx expirar", elapsed)
	}
}
