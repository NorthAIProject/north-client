package day

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/checkins/checkin"
	"github.com/NorthAIProject/north-client/internal/dashboard"
	"github.com/NorthAIProject/north-client/internal/day/day"
	"github.com/NorthAIProject/north-client/internal/goals"
	"github.com/NorthAIProject/north-client/internal/habits"
	"github.com/NorthAIProject/north-client/internal/insights"
	"github.com/NorthAIProject/north-client/internal/reports/report"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/lifecycle"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
	"github.com/NorthAIProject/north-client/internal/users"
	"github.com/NorthAIProject/north-client/internal/workouts"
)

// The live day is what the top of Today, the meal targets and the coach's
// first suggestions all read: one date, small enough to fetch again after
// every log. Load above is the long view of the same date. Both read food,
// water, sleep and workouts through the same loaders, so they cannot disagree.

// What the live day reads beyond Load's slices.
type (
	// CheckInLog reads check-ins by date. checkins.Service is one.
	CheckInLog interface {
		ListBetween(ctx context.Context, userID uuid.UUID, rg timerange.Range) ([]checkin.CheckIn, error)
		StreakAt(ctx context.Context, user users.User, now time.Time) (int, error)
	}
	// Training is the training week. workouts.Service is one.
	Training interface {
		WeekOf(ctx context.Context, user users.User, now, date time.Time) (workouts.WeekProgress, error)
		Board(ctx context.Context, user users.User, now time.Time, week workouts.WeekProgress) (days, left []workouts.BoardDay, err error)
		SessionMinutes(ctx context.Context, user users.User, intakeID uuid.UUID) (int, error)
	}
	// Recovery is the one readiness rule. insights.RecoverySource is one.
	Recovery interface {
		Recovery(ctx context.Context, user users.User, now time.Time) (insights.RecoveryData, error)
	}
	Habits interface {
		List(ctx context.Context, user users.User, activeOnly bool) ([]habits.Habit, error)
		CompletionsBetween(ctx context.Context, user users.User, rg timerange.Range) ([]habits.Completion, error)
	}
	Goals interface {
		ListActive(ctx context.Context, userID uuid.UUID) ([]goals.Goal, error)
	}
)

// WithBriefings lets the live day point at the morning's briefing. A setter
// for the reason dashboard.Service.WithBriefings is one: reports are built
// after this service.
func (s *Service) WithBriefings(b dashboard.Briefings) *Service {
	s.briefings = b
	return s
}

// Workout states beyond the week's own (workouts.StatePlanned and the rest).
const (
	// WorkoutRest is a day the training week leaves free.
	WorkoutRest = "rest"
	// WorkoutNone is a day with no training week to read: no plan, or a date
	// outside the weeks that are known.
	WorkoutNone = "none"
)

// Workout is the plan's session on the date. Session is set unless State is
// WorkoutRest or WorkoutNone.
type Workout struct {
	State   string
	Session *workouts.BoardDay
	// Minutes is how long the session was asked to be; zero is unknown.
	Minutes int
	// Lighter is today's session taken at about 60% of its sets.
	Lighter bool
	// MovedFrom is the weekday the session was moved here from.
	MovedFrom string
}

// MissedSession is this week's oldest missed session and the soonest day it
// could still be trained.
type MissedSession struct {
	Label string
	To    time.Time
}

type HabitDay struct {
	ID   uuid.UUID
	Name string
	Done bool
}

// Live is one local date as it stands.
type Live struct {
	Date    time.Time // midnight, in the reader's zone
	Now     time.Time // in the reader's zone
	IsToday bool

	Workout Workout
	// Finished are the day's finished sessions, planned or not.
	Finished day.Workouts
	// SessionsDone of SessionsPlanned is the plan's week around the date. A
	// skipped session was still planned.
	SessionsDone    int
	SessionsPlanned int
	// Missed is only known for today.
	Missed *MissedSession

	Food    day.Food
	Water   day.Water
	Sleep   *day.Sleep
	CheckIn *checkin.CheckIn
	Habits  []HabitDay

	// Recovery and Briefing are only ever about today.
	Recovery insights.RecoveryData
	Briefing *report.Report

	// Goal and Streak are as of now, whichever date is read.
	Goal   *goals.Goal
	Streak int
}

// BriefingStale reports that something the briefing speaks about was logged
// after it was written.
func (l Live) BriefingStale() bool {
	if l.Briefing == nil || l.Briefing.GeneratedAt == nil {
		return false
	}
	last := later(l.Food.LastAt, l.Finished.LastAt)
	if l.CheckIn != nil {
		last = later(last, l.CheckIn.UpdatedAt)
	}
	return last.After(*l.Briefing.GeneratedAt)
}

// LoadLive gathers one date, with Load's error policy: a missing row is an
// empty card, a real error fails the read rather than showing a half-truth.
func (s *Service) LoadLive(ctx context.Context, user users.User, date, now time.Time) (Live, error) {
	now = now.In(user.Location())
	date = timerange.StartOfDay(date.In(user.Location()))
	rg := timerange.Between(date, timerange.AddDays(date, 1))
	live := Live{Date: date, Now: now, IsToday: rg.Contains(now)}

	// The shared loaders each fill their own fields of a Snapshot.
	var shared Snapshot
	g, gctx := lifecycle.WithContext(ctx)
	g.Go(func() error { return s.loadFood(gctx, user, date, &shared) })
	g.Go(func() error { return s.loadWater(gctx, user, rg, &shared) })
	g.Go(func() error { return s.loadSleep(gctx, user, rg, &shared) })
	g.Go(func() error { return s.loadWorkouts(gctx, user, rg, &shared) })
	g.Go(func() error { return s.loadTraining(gctx, user, &live) })
	g.Go(func() error { return s.loadHabits(gctx, user, rg, &live) })
	if s.checkInLog != nil {
		g.Go(func() error {
			list, err := s.checkInLog.ListBetween(gctx, user.ID, rg)
			if len(list) > 0 {
				live.CheckIn = &list[0]
			}
			return err
		})
		g.Go(func() (err error) {
			live.Streak, err = s.checkInLog.StreakAt(gctx, user, now)
			return err
		})
	}
	if s.goals != nil {
		g.Go(func() error {
			active, err := s.goals.ListActive(gctx, user.ID)
			if len(active) > 0 {
				live.Goal = &active[0]
			}
			return err
		})
	}
	if s.recovery != nil && live.IsToday {
		g.Go(func() (err error) {
			live.Recovery, err = s.recovery.Recovery(gctx, user, now)
			return err
		})
	}
	if s.briefings != nil && live.IsToday {
		g.Go(func() error {
			latest, err := s.briefings.LatestBriefing(gctx, user.ID)
			if apperr.Is(err, apperr.ErrNotFound) {
				return nil // The briefing is opt-in; most days have none.
			}
			if err == nil && latest.StartsOn(date) {
				live.Briefing = &latest
			}
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return Live{}, err
	}
	live.Food, live.Water, live.Sleep, live.Finished = shared.Food, shared.Water, shared.Sleep, shared.Workouts
	return live, nil
}

// loadTraining finds the date's session in its training week, and how that
// week is going.
func (s *Service) loadTraining(ctx context.Context, user users.User, live *Live) error {
	live.Workout.State = WorkoutNone
	if s.training == nil {
		return nil
	}
	week, err := s.training.WeekOf(ctx, user, live.Now, live.Date)
	if err != nil {
		return err
	}
	days, left, err := s.training.Board(ctx, user, live.Now, week)
	if err != nil {
		return err
	}
	// A week someone emptied by hand is a rest week; any other empty one is
	// the absence of a plan.
	if len(days)+len(left) == 0 && !week.Custom {
		return nil
	}

	live.Workout.State = WorkoutRest
	for _, d := range append(days[:len(days):len(days)], left...) {
		if d.State == workouts.StateMoved || (d.BeforeStart && !d.Completed) {
			continue
		}
		live.SessionsPlanned++
		if d.State == workouts.StateCompleted {
			live.SessionsDone++
		}
	}
	session := sessionOn(days, left, live.Date)
	if live.IsToday {
		// Thursday's session started on a Wednesday is what Wednesday is doing.
		if i := slices.IndexFunc(days, func(d workouts.BoardDay) bool { return d.State == workouts.StateActive }); i >= 0 {
			session = &days[i]
		}
	}
	if session != nil {
		live.Workout = Workout{
			State: session.State, Session: session, MovedFrom: movedFrom(left, *session),
			Lighter: live.IsToday && week.LighterToday == session.Weekday && session.Outcome == "",
		}
		if live.Workout.Minutes, err = s.training.SessionMinutes(ctx, user, session.IntakeID); err != nil {
			return err
		}
	}
	if live.IsToday {
		live.Missed = missedIn(days, week, live.Now)
	}
	return nil
}

// sessionOn is date's session: the one the day trains, or else the last one
// that left it. A day from before the plan was taken up asked for nothing.
func sessionOn(days, left []workouts.BoardDay, date time.Time) *workouts.BoardDay {
	for _, d := range days {
		if d.Date.Equal(date) && (d.Completed || !d.BeforeStart) {
			return &d
		}
	}
	var gone *workouts.BoardDay
	for _, d := range left {
		if d.Date.Equal(date) {
			gone = &d
		}
	}
	return gone
}

// movedFrom is the weekday session came from this week, or empty.
func movedFrom(left []workouts.BoardDay, session workouts.BoardDay) string {
	for _, d := range left {
		if d.MovedTo == session.Weekday && d.IntakeID == session.IntakeID && d.DayIndex == session.DayIndex && d.Seq == session.Seq {
			return d.Weekday
		}
	}
	return ""
}

// missedIn is the oldest missed session that still has a day to move to.
func missedIn(days []workouts.BoardDay, week workouts.WeekProgress, now time.Time) *MissedSession {
	for _, d := range days {
		if d.State != workouts.StateMissed {
			continue
		}
		for _, to := range week.FreeDays(d.Weekday, now) {
			for i := range 7 {
				if date := timerange.AddDays(week.Start, i); date.Weekday().String() == to {
					return &MissedSession{Label: d.Label, To: date}
				}
			}
		}
	}
	return nil
}

// loadHabits lists the habits due on rg's day, and any kept on it anyway.
func (s *Service) loadHabits(ctx context.Context, user users.User, rg timerange.Range, live *Live) error {
	if s.habits == nil {
		return nil
	}
	active, err := s.habits.List(ctx, user, true)
	if err != nil || len(active) == 0 {
		return err
	}
	kept, err := s.habits.CompletionsBetween(ctx, user, rg)
	if err != nil {
		return err
	}
	done := make(map[uuid.UUID]bool, len(kept))
	for _, c := range kept {
		done[c.HabitID] = true
	}
	for _, h := range active {
		due := h.ScheduledOn(live.Date) && h.CreatedAt.Before(rg.Until)
		if due || done[h.ID] {
			live.Habits = append(live.Habits, HabitDay{ID: h.ID, Name: h.Name, Done: done[h.ID]})
		}
	}
	return nil
}
