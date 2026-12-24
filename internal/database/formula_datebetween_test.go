package database

import (
	"fmt"
	"testing"
	"time"
)

func TestFormulaDateBetweenWholeUnits(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		a, b string
		unit string
		want float64
	}{
		// Years: only complete years count.
		{"years one day apart across new year", "2025-01-01", "2024-12-31", "years", 0},
		{"years singular alias", "2025-01-01", "2024-12-31", "year", 0},
		{"years day before birthday", "2025-06-14", "2000-06-15", "years", 24},
		{"years on birthday", "2025-06-15", "2000-06-15", "years", 25},
		{"years day after birthday", "2025-06-16", "2000-06-15", "years", 25},
		{"years unit is trimmed and case-insensitive", "2025-06-15", "2000-06-15", " Years ", 25},
		{"years exactly one", "2025-01-01", "2024-01-01", "years", 1},
		{"years negative truncates toward zero", "2000-06-15", "2025-06-14", "years", -24},
		{"years negative less than one year", "2024-12-31", "2025-01-01", "years", 0},
		{"years leap day before anniversary", "2001-02-28", "2000-02-29", "years", 0},
		{"years leap day after anniversary", "2001-03-01", "2000-02-29", "years", 1},

		// Months: only complete months count.
		{"months one day apart across month end", "2024-02-01", "2024-01-31", "months", 0},
		{"months month end to leap february end", "2024-02-29", "2024-01-31", "months", 0},
		{"months month end to march 1", "2024-03-01", "2024-01-31", "months", 1},
		{"months same day next month", "2024-02-15", "2024-01-15", "months", 1},
		{"months day before same day", "2024-02-14", "2024-01-15", "months", 0},
		{"months unit is trimmed and case-insensitive", "2024-02-15", "2024-01-15", " Months ", 1},
		{"months eleven across year", "2025-01-14", "2024-01-15", "months", 11},
		{"months twelve across year", "2025-01-15", "2024-01-15", "months", 12},
		{"months negative whole", "2024-01-15", "2024-03-15", "months", -2},
		{"months negative partial", "2024-01-16", "2024-03-15", "months", -1},
		{"months time of day before", "2024-02-15T09:00", "2024-01-15T10:00", "months", 0},
		{"months time of day equal", "2024-02-15T10:00", "2024-01-15T10:00", "months", 1},

		// Days keep working as before.
		{"days one day apart", "2025-01-01", "2024-12-31", "days", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expr := fmt.Sprintf(`dateBetween(%q, %q, %q)`, tc.a, tc.b, tc.unit)
			v := EvaluateFormula(nil, nil, expr, now)
			if v.Kind != ValNumber || v.Number != tc.want {
				t.Fatalf("%s => %+v, want number %v", expr, v, tc.want)
			}
		})
	}
}

func TestFormulaDateBetweenAgeColumn(t *testing.T) {
	const expr = `dateBetween(today(), parseDate("2000-06-15"), "years")`
	cases := []struct {
		now  time.Time
		want float64
	}{
		{time.Date(2025, 6, 14, 12, 0, 0, 0, time.UTC), 24},
		{time.Date(2025, 6, 15, 0, 0, 0, 0, time.UTC), 25},
		{time.Date(2025, 6, 15, 23, 59, 0, 0, time.UTC), 25},
		{time.Date(2025, 6, 16, 12, 0, 0, 0, time.UTC), 25},
		{time.Date(2026, 6, 14, 12, 0, 0, 0, time.UTC), 25},
	}
	for _, tc := range cases {
		v := EvaluateFormula(nil, nil, expr, tc.now)
		if v.Kind != ValNumber || v.Number != tc.want {
			t.Errorf("age on %s => %+v, want number %v", tc.now.Format("2006-01-02"), v, tc.want)
		}
	}
}

func TestFormulaDateBetweenMixedTimezones(t *testing.T) {
	jst := time.FixedZone("Asia/Tokyo", 9*3600)
	now := time.Date(2025, 1, 1, 1, 0, 0, 0, jst) // 2024-12-31T16:00:00Z

	st := &Store{
		db: &Database{
			Properties: []Property{
				{ID: "created", Name: "Created", Type: PropCreatedTime},
			},
		},
	}
	rec := &Record{
		CreatedAt: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), // 2024-01-01T09:00:00+09:00
	}

	cases := []struct {
		name string
		expr string
		want float64
	}{
		// Local now() vs UTC PropCreatedTime: 8 hours short of 1 year in every timezone.
		{"created_time years before anniversary", `dateBetween(now(), prop("Created"), "years")`, 0},
		{"created_time months before anniversary", `dateBetween(now(), prop("Created"), "months")`, 11},
		{"created_time reversed symmetry", `dateBetween(prop("Created"), now(), "months")`, -11},

		// Mixed RFC3339 offsets: 30d 16h elapsed (short of 1 month in both +09:00 and UTC).
		{"mixed offsets under one month", `dateBetween("2025-02-01T01:00:00+09:00", "2025-01-01T00:00:00Z", "months")`, 0},
		{"mixed offsets reversed", `dateBetween("2025-01-01T00:00:00Z", "2025-02-01T01:00:00+09:00", "months")`, 0},
		{"mixed offsets exact one month", `dateBetween("2025-02-01T09:00:00+09:00", "2025-01-01T00:00:00Z", "months")`, 1},
		{"same instant different offsets", `dateBetween("2025-01-01T09:00:00+09:00", "2025-01-01T00:00:00Z", "months")`, 0},

		// Matching RFC3339 offsets stay on their shared clock.
		{"matching offsets one month", `dateBetween("2025-02-01T01:00:00+09:00", "2025-01-01T01:00:00+09:00", "months")`, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := EvaluateFormula(st, rec, tc.expr, now)
			if v.Kind != ValNumber || v.Number != tc.want {
				t.Fatalf("%s => %+v, want number %v", tc.expr, v, tc.want)
			}
		})
	}
}
