package main

import (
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
