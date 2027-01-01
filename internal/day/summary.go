package day

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/NorthAIProject/north-client/internal/day/day"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
	"github.com/NorthAIProject/north-client/internal/workouts"
)

// The words at the top of Today come from fixed rules over Live, never from a
// model: everything said here is a field the same response carries, so the
// sentence cannot contradict the cards under it.

const (
	// maxPrompts is how many suggestions the coach's empty chat offers.
	maxPrompts = 4
	// labelRunes keeps a long session name from pushing a sentence past two
	// lines.
	labelRunes = 40
	// shortNight is a night worth asking the coach about.
	shortNight = 6 * 60
	// proteinWorthAsking is the gap, in grams, a meal could usefully close.
	proteinWorthAsking = 20
)

// Summary is today in at most two sentences: the training, then the recovery
// it will be done on or what is still to log. Empty for any other date.
func (l Live) Summary(ctx context.Context) string {
	if !l.IsToday {
		return ""
	}
	first := l.trainingLine(ctx)
	var second string
	switch l.Workout.State {
	case workouts.StateActive:
		// Mid-session there is nothing else to do yet.
	case workouts.StatePlanned:
		if second = l.recoveryLine(ctx); second == "" {
			second = l.logLine(ctx)
		}
	default:
		second = l.logLine(ctx)
	}
	return strings.TrimSpace(first + " " + second)
}

func (l Live) trainingLine(ctx context.Context) string {
	label := l.sessionLabel(ctx)
	switch l.Workout.State {
	case workouts.StateCompleted:
		return i18n.Tf(ctx, "day.live.done", label)
	case workouts.StateActive:
		return i18n.Tf(ctx, "day.live.active", label)
	case workouts.StateSkipped:
		return i18n.Tf(ctx, "day.live.skipped", label)
	case workouts.StateMoved:
		return i18n.Tf(ctx, "day.live.moved", label, weekdayName(ctx, l.Workout.Session.MovedTo))
	case workouts.StatePlanned:
		switch {
		case l.Workout.Lighter:
			return i18n.Tf(ctx, "day.live.planned.lighter", label)
		case l.Workout.Minutes > 0:
			return i18n.Tf(ctx, "day.live.planned.minutes", label, l.Workout.Minutes)
		}
		return i18n.Tf(ctx, "day.live.planned", label)
	case WorkoutRest:
		if l.Finished.Minutes > 0 {
			return i18n.Tf(ctx, "day.live.rest.active", l.Finished.Minutes)
		}
		return i18n.T(ctx, "day.live.rest")
	}
	if l.Finished.Minutes > 0 {
		return i18n.Tf(ctx, "day.live.moving", l.Finished.Minutes)
	}
	return ""
}

func (l Live) recoveryLine(ctx context.Context) string {
	if !l.Recovery.Score.HasData {
		return ""
	}
	return i18n.Tf(ctx, "day.live.recovery", l.Recovery.Score.Points, strings.ToLower(l.Recovery.WordIn(ctx)))
}

// logLine names what today has no record of yet.
func (l Live) logLine(ctx context.Context) string {
	var open []string
	for _, item := range []struct {
		key    string
		logged bool
	}{
		{"sleep", l.Sleep != nil},
		{"meals", l.Food.Logged()},
		{"water", l.Water.TotalML > 0},
		{"checkin", l.CheckIn != nil},
	} {
		if !item.logged {
			open = append(open, i18n.T(ctx, "day.live.item."+item.key))
		}
	}
	if len(open) == 0 {
		return i18n.T(ctx, "day.live.complete")
	}
	list := open[0]
	if last := len(open) - 1; last > 0 {
		list = strings.Join(open[:last], ", ") + i18n.T(ctx, "day.live.and") + open[last]
	}
	return i18n.Tf(ctx, "day.live.open", list)
}

// CoachPrompts are things worth asking the coach today, in the person's own
// voice, most pressing first. None for any other date.
func (l Live) CoachPrompts(ctx context.Context) []string {
	out := []string{}
	if !l.IsToday {
		return out
	}
	add := func(when bool, key string, args ...any) {
		if when && len(out) < maxPrompts {
			out = append(out, i18n.Tf(ctx, "day.prompt."+key, args...))
		}
	}
	label, state := l.sessionLabel(ctx), l.Workout.State
	if m := l.Missed; m != nil {
		add(true, "move", shorten(ctx, m.Label), weekdayName(ctx, m.To.Weekday().String()))
	}
	planned := state == workouts.StatePlanned
	add(planned && !l.Workout.Lighter && l.Recovery.Low(), "lighter", label)
	add(planned, "before", label)
	add(state == workouts.StateCompleted, "compare", label)
	add(state == WorkoutNone, "plan")
	if l.Sleep != nil {
		add(l.Sleep.TotalMinutes < shortNight, "slept", day.FormatMinutes(l.Sleep.TotalMinutes))
	}
	protein := int(math.Round(l.Food.ProteinGoalG) - math.Round(l.Food.ProteinG))
	add(!l.Food.Logged(), "meals")
	add(l.Food.Logged() && l.Food.HasGoal && protein >= proteinWorthAsking, "protein", protein)
	if l.Goal != nil {
		add(true, "goal", shorten(ctx, l.Goal.Title))
	}
	add(l.SessionsPlanned > 0, "week")
	return out
}

func (l Live) sessionLabel(ctx context.Context) string {
	if l.Workout.Session == nil {
		return ""
	}
	return shorten(ctx, l.Workout.Session.Label)
}

// shorten keeps a name someone typed to what a sentence can hold, and names a
// session that has none.
func shorten(ctx context.Context, name string) string {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return i18n.T(ctx, "day.live.session")
	}
	if r := []rune(name); len(r) > labelRunes {
		return strings.TrimSpace(string(r[:labelRunes-1])) + "…"
	}
	return name
}

// weekdayName is an English weekday name in ctx's language.
func weekdayName(ctx context.Context, english string) string {
	for d := time.Sunday; d <= time.Saturday; d++ {
		if d.String() == english {
			return i18n.T(ctx, "weekday.long."+strconv.Itoa(int(d)))
		}
	}
	return english
}
