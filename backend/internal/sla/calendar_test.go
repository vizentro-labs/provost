package sla

import (
	"testing"
	"time"
)

func mustCal(t *testing.T, tz string) *Calendar {
	t.Helper()
	c, err := NewCalendar(tz, []Window{{Days: []int{1, 2, 3, 4, 5}, Start: "09:00", End: "17:00"}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNilCalendarIs24x7(t *testing.T) {
	var c *Calendar
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	if got := c.Add(now, 90*time.Minute); !got.Equal(now.Add(90 * time.Minute)) {
		t.Fatal(got)
	}
	if c.Between(now, now.Add(time.Hour)) != time.Hour {
		t.Fatal("between")
	}
}

func TestAddWithinDay(t *testing.T) {
	c := mustCal(t, "UTC")
	mon := time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC) // Monday
	if got, want := c.Add(mon, 2*time.Hour), mon.Add(2*time.Hour); !got.Equal(want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestAddSpillsToNextBusinessDay(t *testing.T) {
	c := mustCal(t, "UTC")
	fri := time.Date(2026, 3, 6, 16, 0, 0, 0, time.UTC) // Friday 16:00, 1h left
	got := c.Add(fri, 3*time.Hour)                      // 1h Fri + 2h Mon
	want := time.Date(2026, 3, 9, 11, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestAddStartsOutsideHours(t *testing.T) {
	c := mustCal(t, "UTC")
	sat := time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC)
	got := c.Add(sat, 30*time.Minute)
	want := time.Date(2026, 3, 9, 9, 30, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestBetweenCountsOnlyBusinessTime(t *testing.T) {
	c := mustCal(t, "UTC")
	a := time.Date(2026, 3, 6, 15, 0, 0, 0, time.UTC) // Fri 15:00
	b := time.Date(2026, 3, 9, 10, 0, 0, 0, time.UTC) // Mon 10:00
	if got := c.Between(a, b); got != 3*time.Hour {   // 2h Fri + 1h Mon
		t.Fatalf("got %v", got)
	}
	if c.Between(b, a) != 0 {
		t.Fatal("reversed range must be zero")
	}
}

func TestAddAndBetweenAreInverse(t *testing.T) {
	c := mustCal(t, "America/New_York")
	start := time.Date(2026, 3, 5, 13, 0, 0, 0, time.UTC)
	for _, d := range []time.Duration{time.Minute, 7 * time.Hour, 40 * time.Hour, 9 * 24 * time.Hour} {
		end := c.Add(start, d)
		if got := c.Between(start, end); got != d {
			t.Errorf("d=%v: Between(Add) = %v", d, got)
		}
	}
}

func TestDSTTransition(t *testing.T) {
	c := mustCal(t, "America/New_York")
	// Fri 2026-03-06 16:00 EST; DST starts Sun 2026-03-08. 1h Fri + 2h Mon (09:00-11:00 EDT).
	start := time.Date(2026, 3, 6, 16, 0, 0, 0, time.FixedZone("EST", -5*3600))
	got := c.Add(start, 3*time.Hour)
	loc, _ := time.LoadLocation("America/New_York")
	want := time.Date(2026, 3, 9, 11, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("got %v want %v", got.In(loc), want)
	}
}

func TestInvalidCalendars(t *testing.T) {
	bad := [][]Window{
		nil,
		{{Days: []int{1}, Start: "17:00", End: "09:00"}},
		{{Days: []int{7}, Start: "09:00", End: "17:00"}},
		{{Days: nil, Start: "09:00", End: "17:00"}},
		{{Days: []int{1}, Start: "9am", End: "17:00"}},
		{{Days: []int{1}, Start: "09:00", End: "12:00"}, {Days: []int{1}, Start: "11:00", End: "17:00"}},
	}
	for i, w := range bad {
		if _, err := NewCalendar("UTC", w); err == nil {
			t.Errorf("case %d should fail", i)
		}
	}
	if _, err := NewCalendar("Nowhere/Land", []Window{{Days: []int{1}, Start: "09:00", End: "17:00"}}); err == nil {
		t.Error("bad timezone should fail")
	}
}
