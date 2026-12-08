package scheduler

import (
	"testing"
	"time"
)

func TestParseCronEveryHour(t *testing.T) {
	t.Parallel()
	expr, err := ParseCron("0 */1 * * *")
	if err != nil {
		t.Fatal(err)
	}
	hit := time.Date(2026, 12, 8, 15, 0, 0, 0, time.Local)
	miss := time.Date(2026, 12, 8, 15, 1, 0, 0, time.Local)
	if !expr.Matches(hit) {
		t.Fatal("expected hit at minute 0")
	}
	if expr.Matches(miss) {
		t.Fatal("expected miss at minute 1")
	}
}

func TestParseCronRangeAndList(t *testing.T) {
	t.Parallel()
	expr, err := ParseCron("15 0,6,12,18 * * 1-5")
	if err != nil {
		t.Fatal(err)
	}
	// 2026-12-08 是周二
	hit := time.Date(2026, 12, 8, 6, 15, 0, 0, time.Local)
	weekend := time.Date(2026, 12, 12, 6, 15, 0, 0, time.Local) // 周六
	if !expr.Matches(hit) {
		t.Fatal("weekday daytime should match")
	}
	if expr.Matches(weekend) {
		t.Fatal("weekend should not match")
	}
}

func TestParseCronRejectsBad(t *testing.T) {
	t.Parallel()
	if _, err := ParseCron("* * *"); err == nil {
		t.Fatal("expected error")
	}
	if _, err := ParseCron("60 * * * *"); err == nil {
		t.Fatal("expected minute overflow error")
	}
}

func TestParseCronEveryFiveMinutes(t *testing.T) {
	t.Parallel()
	expr, err := ParseCron("*/5 * * * *")
	if err != nil {
		t.Fatal(err)
	}
	hit := time.Date(2026, 12, 8, 10, 15, 0, 0, time.Local)
	miss := time.Date(2026, 12, 8, 10, 16, 0, 0, time.Local)
	if !expr.Matches(hit) || expr.Matches(miss) {
		t.Fatal("*/5 minute step mismatch")
	}
}
