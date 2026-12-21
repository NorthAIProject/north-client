package tstat_test

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/NorthAIProject/north-client/internal/horizon/forecast"
	"github.com/NorthAIProject/north-client/internal/lifts/lift"
	"github.com/NorthAIProject/north-client/internal/trainingstats/tstat"
)

func change(family, key string, from, to float64) tstat.Change {
	return tstat.Change{Family: family, Key: key, Name: key, From: from, To: to}
}

func keys(changes []tstat.Change) string {
	out := make([]string, len(changes))
	for i, c := range changes {
		out[i] = c.Key
	}
	return strings.Join(out, " ")
}

func TestChangeDeltaDirectionAndScore(t *testing.T) {
	cases := []struct {
		c         tstat.Change
		delta     float64
		direction string
		score     float64
		unit      string
	}{
		{change(tstat.FamilyStrength, "squat", 100, 105), 5, tstat.DirectionUp, 2, tstat.UnitPercent},
		{change(tstat.FamilyStrength, "squat", 100, 95), -5, tstat.DirectionDown, 2, tstat.UnitPercent},
		{change(tstat.FamilyStrength, "squat", 0, 95), 0, tstat.DirectionUp, 0, tstat.UnitPercent},
		{change(tstat.FamilyDose, "chest", 8, 12), 4, tstat.DirectionUp, 2, tstat.UnitSetsPerWeek},
		{change(tstat.FamilyDose, "chest", 6, 0), -6, tstat.DirectionDown, 3, tstat.UnitSetsPerWeek},
		{change(tstat.FamilyAdherence, "sessions", 90, 60), -30, tstat.DirectionDown, 3, tstat.UnitPoints},
		{change(tstat.FamilyBody, "trend_weight", 80, 80.6), 0.6, tstat.DirectionUp, 2, tstat.UnitKg},
		{change("mood", "x", 1, 9), 8, tstat.DirectionUp, 0, ""},
	}
	for _, tc := range cases {
		if !near4(tc.c.Delta(), tc.delta) || tc.c.Direction() != tc.direction || !near4(tc.c.Score(), tc.score) || tc.c.Unit() != tc.unit {
			t.Errorf("%+v: delta %v %s score %v unit %q, want %v %s %v %q",
				tc.c, tc.c.Delta(), tc.c.Direction(), tc.c.Score(), tc.c.Unit(), tc.delta, tc.direction, tc.score, tc.unit)
		}
		if tc.c.Magnitude() < 0 {
			t.Errorf("%+v: negative magnitude", tc.c)
		}
	}
}

func near4(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestRank(t *testing.T) {
	cases := []struct {
		name string
		in   []tstat.Change
		want string
	}{
		{"nothing measured", nil, ""},
		{"everything under its floor", []tstat.Change{
			change(tstat.FamilyStrength, "squat", 100, 102.4),
			change(tstat.FamilyDose, "chest", 10, 11.9),
			change(tstat.FamilyAdherence, "sessions", 80, 89),
			change(tstat.FamilyBody, "trend_weight", 80, 79.75),
		}, ""},
		{"exactly at the floor is kept", []tstat.Change{
			change(tstat.FamilyStrength, "squat", 100, 102.5),
			change(tstat.FamilyDose, "chest", 10, 12),
			change(tstat.FamilyAdherence, "sessions", 80, 70),
		}, "squat sessions chest"}, // all score 1: family order
		{"biggest multiple of its floor first, whatever the unit", []tstat.Change{
			change(tstat.FamilyBody, "trend_weight", 80, 78.8), // 4
			change(tstat.FamilyStrength, "squat", 100, 105),    // 2
			change(tstat.FamilyAdherence, "sessions", 100, 70), // 3
			change(tstat.FamilyDose, "chest", 10, 20),          // 5
			change(tstat.FamilyStrength, "bench", 100, 99),     // under
		}, "chest trend_weight sessions squat"},
		{"at most two of a family", []tstat.Change{
			change(tstat.FamilyStrength, "a", 100, 110),
			change(tstat.FamilyStrength, "b", 100, 120),
			change(tstat.FamilyStrength, "c", 100, 130),
			change(tstat.FamilyStrength, "d", 100, 70),
			change(tstat.FamilyDose, "chest", 10, 14),
		}, "c d chest"}, // c and d tie at 30%: by key
		{"at most five in all", []tstat.Change{
			change(tstat.FamilyStrength, "a", 100, 150),
			change(tstat.FamilyStrength, "b", 100, 140),
			change(tstat.FamilyDose, "chest", 0, 30),
			change(tstat.FamilyDose, "lats", 0, 20),
			change(tstat.FamilyDose, "quads", 0, 40),
			change(tstat.FamilyAdherence, "sessions", 100, 50),
			change(tstat.FamilyBody, "trend_weight", 80, 79),
			change("mood", "x", 0, 100),
		}, "a quads b chest sessions"}, // a and quads tie at 20 floors: strength first
		{"fewer than three is not padded", []tstat.Change{
			change(tstat.FamilyStrength, "a", 100, 110),
			change(tstat.FamilyStrength, "b", 100, 101),
		}, "a"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tstat.Rank(tc.in)
			if keys(got) != tc.want {
				t.Errorf("ranked %q, want %q", keys(got), tc.want)
			}
			// The order must not depend on the order measured in.
			reversed := make([]tstat.Change, len(tc.in))
			for i, c := range tc.in {
				reversed[len(tc.in)-1-i] = c
			}
			if again := tstat.Rank(reversed); keys(again) != tc.want {
				t.Errorf("reversed input ranked %q, want %q", keys(again), tc.want)
			}
		})
	}
}

func TestMonthPeriods(t *testing.T) {
	d := func(y int, m time.Month, day, hour int) time.Time {
		return time.Date(y, m, day, hour, 0, 0, 0, time.UTC)
	}
	cases := []struct {
		name             string
		month, now       time.Time
		running          bool
		curFrom, curTo   time.Time
		prevFrom, prevTo time.Time
		days, prevDays   int
	}{
		{
			"a month that is over, against the whole month before",
			d(2026, 10, 1, 0), d(2026, 11, 20, 12), false,
			d(2026, 10, 1, 0), d(2026, 11, 1, 0), d(2026, 9, 1, 0), d(2026, 10, 1, 0), 31, 30,
		},
		{
			"the running month, day for day",
			d(2026, 11, 1, 0), d(2026, 11, 20, 12), true,
			d(2026, 11, 1, 0), d(2026, 11, 21, 0), d(2026, 10, 1, 0), d(2026, 10, 21, 0), 20, 20,
		},
		{
			"the first day of a month",
			d(2026, 11, 1, 0), d(2026, 11, 1, 0), true,
			d(2026, 11, 1, 0), d(2026, 11, 2, 0), d(2026, 10, 1, 0), d(2026, 10, 2, 0), 1, 1,
		},
		{
			"30 March against February: the shorter month, whole",
			d(2026, 3, 1, 0), d(2026, 3, 30, 9), true,
			d(2026, 3, 1, 0), d(2026, 3, 31, 0), d(2026, 2, 1, 0), d(2026, 3, 1, 0), 30, 28,
		},
		{
			"28 March against February: all 28 days of it",
			d(2026, 3, 1, 0), d(2026, 3, 28, 9), true,
			d(2026, 3, 1, 0), d(2026, 3, 29, 0), d(2026, 2, 1, 0), d(2026, 3, 1, 0), 28, 28,
		},
		{
			"10 March against the first ten days of February",
			d(2026, 3, 1, 0), d(2026, 3, 10, 23), true,
			d(2026, 3, 1, 0), d(2026, 3, 11, 0), d(2026, 2, 1, 0), d(2026, 2, 11, 0), 10, 10,
		},
		{
			"the last day of a month is still running",
			d(2026, 10, 1, 0), d(2026, 10, 31, 23), true,
			d(2026, 10, 1, 0), d(2026, 11, 1, 0), d(2026, 9, 1, 0), d(2026, 10, 1, 0), 31, 30,
		},
		{
			"January reaches back over the year",
			d(2027, 1, 1, 0), d(2027, 1, 5, 8), true,
			d(2027, 1, 1, 0), d(2027, 1, 6, 0), d(2026, 12, 1, 0), d(2026, 12, 6, 0), 5, 5,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cur, prev, running := tstat.MonthPeriods(tc.month, tc.now)
			if running != tc.running {
				t.Errorf("running = %v", running)
			}
			if !cur.Since.Equal(tc.curFrom) || !cur.Until.Equal(tc.curTo) || !prev.Since.Equal(tc.prevFrom) || !prev.Until.Equal(tc.prevTo) {
				t.Errorf("current %s to %s, previous %s to %s", cur.Since.Format(time.DateOnly), cur.Until.Format(time.DateOnly),
					prev.Since.Format(time.DateOnly), prev.Until.Format(time.DateOnly))
			}
			if cur.Days() != tc.days || prev.Days() != tc.prevDays {
				t.Errorf("days %d against %d, want %d against %d", cur.Days(), prev.Days(), tc.days, tc.prevDays)
			}
			if prev.Days() > cur.Days() && running {
				t.Error("a running month must never be set against more days than it has had")
			}
		})
	}

	// In a zone with daylight saving, a period is still whole days.
	lisbon, err := time.LoadLocation("Europe/Lisbon")
	if err != nil {
		t.Fatal(err)
	}
	cur, prev, _ := tstat.MonthPeriods(time.Date(2026, 4, 1, 0, 0, 0, 0, lisbon), time.Date(2026, 4, 12, 22, 0, 0, 0, time.UTC))
	if cur.Days() != 12 || prev.Days() != 12 || prev.Until.Hour() != 0 {
		t.Errorf("across the clock change: %d against %d days, until %s", cur.Days(), prev.Days(), prev.Until)
	}
}

func TestBestInAndLastIn(t *testing.T) {
	p := tstat.Period{Since: ago(20), Until: ago(10)}
	points := []forecast.Point{{At: ago(25), Value: 200}, {At: ago(20), Value: 100}, {At: ago(15), Value: 120}, {At: ago(11), Value: 110}, {At: ago(10), Value: 300}}
	if best, ok := tstat.BestIn(points, p); !ok || best != 120 {
		t.Errorf("best = %v %v, want 120 (the period's end is not in it)", best, ok)
	}
	if last, ok := tstat.LastIn(points, p); !ok || last != 110 {
		t.Errorf("last = %v %v, want 110", last, ok)
	}
	if _, ok := tstat.BestIn(points, tstat.Period{Since: ago(9), Until: ago(1)}); ok {
		t.Error("an empty period has no best")
	}
	if _, ok := tstat.LastIn(nil, p); ok {
		t.Error("no points, no last")
	}
}

func TestSetsPerWeekIsAWeeklyAverage(t *testing.T) {
	var sets []lift.Set
	sets = append(sets, work("bench-press", "Bench Press", ago(13), 8)...)
	sets = append(sets, work("bench-press", "Bench Press", ago(3), 4)...)
	sets = append(sets, work("", "Sled Push", ago(3), 5)...)
	sets = append(sets, work("bench-press", "Bench Press", ago(30), 9)...) // before the period
	sets = append(sets, lift.Set{ExerciseSlug: "bench-press", Kind: lift.KindWarmup, PerformedAt: ago(3)})
	start := time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC)
	got, working := tstat.SetsPerWeek(sets, weights, tstat.Period{Since: start, Until: start.AddDate(0, 0, 14)})
	if working != 17 {
		t.Errorf("working sets = %d, want 17 with the sled pushes", working)
	}
	if !near(got["chest"], 6) || !near(got["triceps"], 6*lift.SecondaryWeight) || len(got) != 3 {
		t.Errorf("per week = %v, want chest 6 over two weeks", got)
	}
	if empty, n := tstat.SetsPerWeek(sets, weights, tstat.Period{Since: start, Until: start}); len(empty) != 0 || n != 0 {
		t.Errorf("an empty period = %v %d", empty, n)
	}
}

func TestChangeSentences(t *testing.T) {
	cases := []struct {
		c        tstat.Change
		imperial bool
		en       string
	}{
		{
			tstat.Change{Family: tstat.FamilyStrength, Key: "barbell-squat", Name: "Barbell Squat", From: 100, To: 105.04},
			false,
			"Barbell Squat: best estimated max up 5.0%, from 100.0 to 105.0 kg.",
		},
		{
			tstat.Change{Family: tstat.FamilyStrength, Key: "barbell-squat", Name: "Barbell Squat", From: 100, To: 95},
			true,
			"Barbell Squat: best estimated max down 5.0%, from 220.5 to 209.4 lb.",
		},
		{change(tstat.FamilyDose, "chest", 8, 12.34), false, "Chest: up from 8 to 12.3 sets a week on average."},
		{change(tstat.FamilyDose, "lats", 9.5, 4), false, "Lats: down from 9.5 to 4 sets a week on average."},
		{change(tstat.FamilyAdherence, "sessions", 60, 85), false, "Planned sessions done: up from 60% to 85%."},
		{change(tstat.FamilyAdherence, "sessions", 100, 75), false, "Planned sessions done: down from 100% to 75%."},
		{change(tstat.FamilyBody, "trend_weight", 80, 79.14), false, "Trend weight down 0.9 kg, from 80.0 to 79.1 kg."},
		// Converted first, rounded after: 0.86 kg is 1.9 lb, not 0.9 kg in pounds.
		{change(tstat.FamilyBody, "trend_weight", 80, 80.86), true, "Trend weight up 1.9 lb, from 176.4 to 178.3 lb."},
	}
	judging := []string{"good", "bad", "better", "worse", "great", "well done", "should", "bien", "mal", "bom", "mau", "mejor", "peor", "melhor ", "pior"}
	for _, tc := range cases {
		if got := tc.c.In("en", tc.imperial); got != tc.en {
			t.Errorf("got  %q\nwant %q", got, tc.en)
		}
		for _, tag := range locales {
			text := tc.c.In(tag, tc.imperial)
			wellFormed(t, tag, text)
			// "best"/"mejor"/"melhor" name the best lift of the period; any
			// other word of judgement has no place in a neutral fact.
			lower := " " + strings.ToLower(text) + " "
			for _, word := range judging {
				if word == "mejor" || word == "melhor " {
					continue
				}
				if strings.Contains(lower, " "+word+" ") {
					t.Errorf("%s: %q judges (%q)", tag, text, word)
				}
			}
		}
	}
	if got := change("mood", "x", 1, 2).In("en", false); got != "" {
		t.Errorf("an unknown family reads %q", got)
	}
}

func TestChangesRead(t *testing.T) {
	cases := []struct {
		read tstat.ChangesRead
		en   string
	}{
		{tstat.ChangesRead{}, "Too little was logged in both months to compare them."},
		{tstat.ChangesRead{Comparable: true, Items: 3}, "The whole month against the month before."},
		{tstat.ChangesRead{Comparable: true}, "The whole month against the month before. Nothing moved by more than its usual noise: a month much like the one before."},
		{
			tstat.ChangesRead{Comparable: true, Items: 1, Running: true, Days: 30, PreviousDays: 28},
			"The month so far, 30 days, against the first 28 days of the month before.",
		},
		{
			tstat.ChangesRead{Comparable: true, Running: true, Days: 20, PreviousDays: 20},
			"The month so far, 20 days, against the first 20 days of the month before. Nothing moved by more than its usual noise: a month much like the one before.",
		},
	}
	for i, tc := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			if got := tc.read.In("en"); got != tc.en {
				t.Errorf("got  %q\nwant %q", got, tc.en)
			}
			for _, tag := range locales {
				wellFormed(t, tag, tc.read.In(tag))
			}
		})
	}
}
