package api

import "testing"

func TestQuantileInterpolatesInsideTheBucket(t *testing.T) {
	var b [14]int64
	if quantile(b, 0.95) != 0 {
		t.Fatal("no traffic is zero, not NaN")
	}
	// 100 requests, all between 50 and 100 ms (the 0.1 s bucket): the median sits in the middle of that bucket
	b[6] = 100
	if got := quantile(b, 0.5); got < 70 || got > 80 {
		t.Fatalf("median of a 50-100 ms bucket: %v ms", got)
	}
	// 95 fast requests and 5 slow ones: p95 is still fast, p99 is slow
	b = [14]int64{}
	b[2], b[9] = 95, 5 // <=5 ms, and 0.5-1 s
	if p95, p99 := quantile(b, 0.95), quantile(b, 0.99); p95 > 5 || p99 < 500 {
		t.Fatalf("p95 %v ms, p99 %v ms", p95, p99)
	}
}
