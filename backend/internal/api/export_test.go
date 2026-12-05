package api_test

import (
	"context"
	"fmt"
	"strings"

	"github.com/vizentro-labs/provost/internal/sla"
)

func slaScan() (int, error) { return sla.ScanBreaches(context.Background(), pool, 500) }

func slaWarn() (int, error) { return sla.ScanWarnings(context.Background(), pool, 500) }

func bytesContains(b []byte, s string) bool { return strings.Contains(string(b), s) }

func sscanSig(h string, ts *int64, sig *string) (int, error) {
	return fmt.Sscanf(strings.Replace(h, ",", " ", 1), "t=%d v1=%s", ts, sig)
}
