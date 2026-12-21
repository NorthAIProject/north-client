package tstat

import (
	"math"
	"time"

	"github.com/NorthAIProject/north-client/internal/activity/activity"
	"github.com/NorthAIProject/north-client/internal/lifts/lift"
)

// Weekly load is the working sets of a week against the person's own recent
// habit: an exponentially weighted average of their daily sets. It says
// whether a week was more or less than usual for them, and nothing about
// what any amount of training does to a body.

const (
	// LoadSpanDays is the span of the average: about four weeks.
	LoadSpanDays = 28
	// loadAlpha is the weight of the newest day, 2/(span+1).
	loadAlpha = 2.0 / (LoadSpanDays + 1)
	// LoadMinDays is how much history the average needs before a week is
	// compared with it. Under a span of days it is mostly its seed.
	LoadMinDays = LoadSpanDays
	// LoadBelow and LoadAbove bound "about usual": a week under 0.8 of the
	// baseline is below it, one over 1.2 above.
	LoadBelow = 0.8
	LoadAbove = 1.2
)

// Position of a week against the baseline.
const (
	LoadPositionBelow  = "below"
	LoadPositionSteady = "steady"
	LoadPositionAbove  = "above"
)

// LoadWeek is one week's working sets and the baseline at its end.
type LoadWeek struct {
	Start time.Time
	Sets  int
	// Baseline is seven times the daily average as it stood at the end of
	// the week (or today, in a week still running): a usual week's sets.
	// The average has the week itself in it, so a week is compared with a
	// habit it has already moved a little.
	Baseline float64
}

// Position is where the week sits against its baseline. Empty with no
// baseline to compare with.
func (w LoadWeek) Position() string {
	switch sets := float64(w.Sets); {
	case w.Baseline <= 0:
		return ""
	case sets < LoadBelow*w.Baseline:
		return LoadPositionBelow
	case sets > LoadAbove*w.Baseline:
		return LoadPositionAbove
	default:
		return LoadPositionSteady
	}
}

// Daily is working sets per calendar day, every day from the first one with
// a set to today, rest days included as zeros.
type Daily struct {
	// First is local midnight of the first day; Sets[i] is day First+i.
	First time.Time
	Sets  []int
	// average[i] is the weighted average at the end of day i.
	average []float64
}

// Days is how many days of history there are.
func (d Daily) Days() int { return len(d.Sets) }

// DailySets counts working sets per calendar day in loc, up to and
// including now's day. Sets after now are left out.
//
// The average runs over every day, rest days too: an average of training
// days only would call three sessions a week a habit of training daily. It
// is seeded with the plain mean of the first LoadSpanDays days (or of all
// of them, when there are fewer), so it starts at the person's level rather
// than climbing to it from their first session.
func DailySets(sets []lift.Set, loc *time.Location, now time.Time) Daily {
	if loc == nil {
		loc = time.UTC
	}
	today := dayOf(now, loc)
	perDay := map[string]int{}
	var first time.Time
	for _, s := range lift.Working(sets) {
		if s.PerformedAt.After(now) {
			continue
		}
		day := dayOf(s.PerformedAt, loc)
		perDay[day.Format(time.DateOnly)]++
		if first.IsZero() || day.Before(first) {
			first = day
		}
	}
	if first.IsZero() {
		return Daily{}
	}
	out := Daily{First: first}
	for day := first; !day.After(today); day = day.AddDate(0, 0, 1) {
		out.Sets = append(out.Sets, perDay[day.Format(time.DateOnly)])
	}

	seedDays := min(len(out.Sets), LoadSpanDays)
	seed := 0.0
	for _, n := range out.Sets[:seedDays] {
		seed += float64(n)
	}
	seed /= float64(seedDays)
	out.average = make([]float64, len(out.Sets))
	prev := seed
	for i, n := range out.Sets {
		prev = loadAlpha*float64(n) + (1-loadAlpha)*prev
		out.average[i] = prev
	}
	return out
}

// Week is the week starting on weekStart (a Monday, local midnight): its
// sets, and the baseline at its last day on record.
func (d Daily) Week(weekStart time.Time) LoadWeek {
	out := LoadWeek{Start: weekStart}
	last := -1
	for i := range d.Sets {
		day := d.First.AddDate(0, 0, i)
		if day.Before(weekStart) {
			continue
		}
		if !day.Before(weekStart.AddDate(0, 0, 7)) {
			break
		}
		out.Sets += d.Sets[i]
		last = i
	}
	if last >= 0 {
		out.Baseline = 7 * d.average[last]
	}
	return out
}

// Load is the weekly load block.
type Load struct {
	// Days is how many days of history the baseline rests on.
	Days int
	// Weekly is the weeks asked for, oldest first.
	Weekly []LoadWeek
	// Last is the latest finished week, which Position is read from: a week
	// still running is always under a full week's baseline.
	Last LoadWeek
}

// LoadOf reads the weeks starting on weekStarts, and the last finished week
// as of now.
func LoadOf(d Daily, weekStarts []time.Time, loc *time.Location, now time.Time) Load {
	out := Load{Days: d.Days(), Weekly: make([]LoadWeek, 0, len(weekStarts))}
	for _, start := range weekStarts {
		out.Weekly = append(out.Weekly, d.Week(start))
	}
	out.Last = d.Week(activity.WeekStart(now, loc).AddDate(0, 0, -7))
	return out
}

// Ready reports whether there is enough history to compare a week with,
// and a habit in it: somebody who last trained months ago has the days but
// an average decayed to nothing, and a week is not below a usual of zero.
func (l Load) Ready() bool { return l.Days >= LoadMinDays && l.Recent() }

// Recent reports whether the baseline of the last finished week is at least
// one set a week once rounded.
func (l Load) Recent() bool { return math.Round(l.Last.Baseline) >= 1 }

// Position is the last finished week's, or empty when not Ready.
func (l Load) Position() string {
	if !l.Ready() {
		return ""
	}
	return l.Last.Position()
}

func dayOf(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}
