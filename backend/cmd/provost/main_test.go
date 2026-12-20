package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vizentro-labs/provost/internal/auth"
)

func TestCheckSuppliedToken(t *testing.T) {
	good := auth.TokenPrefix + strings.Repeat("a", 43)
	if err := checkSuppliedToken(good); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "secret", auth.TokenPrefix, auth.TokenPrefix + "short", "xxx_" + strings.Repeat("a", 60)} {
		if checkSuppliedToken(bad) == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestWorkerHealth(t *testing.T) {
	var down error
	h := workerHealth(func(context.Context) error { return down })
	get := func(path string) int {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w.Code
	}
	check := func(path string, want int) {
		t.Helper()
		if got := get(path); got != want {
			t.Fatalf("GET %s: got %d, want %d", path, got, want)
		}
	}
	check("/healthz", 200)
	check("/readyz", 200)
	check("/api/v1/me", 404) // a worker never serves the API
	check("/metrics", 404)
	down = errors.New("no database")
	check("/healthz", 200) // a database outage must not restart the worker
	check("/readyz", 503)
}
