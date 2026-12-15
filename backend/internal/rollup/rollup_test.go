package rollup

import (
	"crypto/rand"
	"testing"
	"time"

	"access-log-analytics/internal/config"
	"access-log-analytics/internal/model"
)

func enable(t *testing.T, on bool) {
	t.Helper()
	if err := config.SetRollupConfig(model.RollupConfig{Enabled: on, BackfillDays: 30}); err != nil {
		t.Fatal(err)
	}
}

func TestPlan(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("ADMIN_USER", "fixture-user")
	t.Setenv("ADMIN_PASSWORD", rand.Text())
	t.Setenv("JWT_SECRET", "")
	if _, err := config.InitConfig(); err != nil {
		t.Fatal(err)
	}

	day := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	at := func(hour, minute int) time.Time {
		return day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
	}
	m := New(nil)
	m.loaded, m.tzAligned = true, true
	for h := 2; h < 20; h++ { // hours 02:00 .. 19:00 are rolled up
		m.done[at(h, 0).Unix()] = struct{}{}
	}

	if _, ok := m.Plan(at(3, 20), at(15, 40)); ok {
		t.Fatal("the rollup was used while the feature is off")
	}
	enable(t, true)

	// Partial hours at both ends go to the raw log, whole hours in between to the rollup.
	p, ok := m.Plan(at(3, 20), at(15, 40))
	if !ok || !p.MidStart.Equal(at(4, 0)) || !p.MidEnd.Equal(at(15, 0)) || !p.Start.Equal(at(3, 20)) || !p.End.Equal(at(15, 40)) {
		t.Fatalf("unexpected plan: %+v ok=%v", p, ok)
	}
	// On exact hour boundaries nothing is left for the raw log at the start.
	if p, ok := m.Plan(at(4, 0), at(15, 0)); !ok || !p.MidStart.Equal(at(4, 0)) || !p.MidEnd.Equal(at(15, 0)) {
		t.Fatalf("hour-aligned range: %+v ok=%v", p, ok)
	}
	// Recent hours not rolled up yet are read raw, as long as that tail is short.
	if p, ok := m.Plan(at(5, 0), at(22, 30)); !ok || !p.MidEnd.Equal(at(20, 0)) {
		t.Fatalf("range past the rolled-up hours: %+v ok=%v", p, ok)
	}
	for name, r := range map[string][2]time.Time{
		"tail too long to scan raw":     {at(5, 0), at(26, 0)},
		"starts before the rollup does": {at(0, 30), at(15, 0)},
		"too short to be worth it":      {at(4, 10), at(6, 50)},
	} {
		if p, ok := m.Plan(r[0], r[1]); ok {
			t.Errorf("%s: rollup used anyway: %+v", name, p)
		}
	}
	// A gap in the middle stops the rollup part there; the rest must then be a short raw tail.
	delete(m.done, at(9, 0).Unix())
	if p, ok := m.Plan(at(4, 0), at(11, 30)); !ok || !p.MidEnd.Equal(at(9, 0)) {
		t.Fatalf("gap at 09:00: %+v ok=%v", p, ok)
	}
	if _, ok := m.Plan(at(4, 0), at(19, 0)); ok {
		t.Fatal("a gap far from the end must send the query to the raw log")
	}

	// A server whose UTC offset is not whole hours groups by different hour boundaries.
	m.tzAligned = false
	if _, ok := m.Plan(at(3, 20), at(8, 40)); ok {
		t.Fatal("the rollup was used with a half-hour time zone")
	}
	m.tzAligned, m.loaded = true, false
	if _, ok := m.Plan(at(3, 20), at(8, 40)); ok {
		t.Fatal("the rollup was used before its progress was loaded")
	}
}

func TestHourBoundaries(t *testing.T) {
	sh := time.FixedZone("CST", 8*3600)
	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, sh) // 01:00 UTC exactly
	if !hourFloor(t0).Equal(t0) || !hourCeil(t0).Equal(t0) {
		t.Fatal("an exact hour must be its own floor and ceiling")
	}
	t1 := t0.Add(time.Second)
	if !hourFloor(t1).Equal(t0) || !hourCeil(t1).Equal(t0.Add(time.Hour)) {
		t.Fatal("floor / ceiling of a time inside an hour are wrong")
	}
}
