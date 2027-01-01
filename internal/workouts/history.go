package workouts

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/activity/activity"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
	"github.com/NorthAIProject/north-client/internal/users"
	"github.com/NorthAIProject/north-client/internal/workouts/plan"
)

// What past weeks asked for. Everything here only reads: a week nobody
// opened while it ran is worked out, never recorded, so looking at history
// cannot change it.

// PlannedWeek is one week as it was planned.
type PlannedWeek struct {
	// Start is the week's Monday, local midnight.
	Start time.Time
	// Recorded is false for a week never opened while it ran, which is read
	// as the active plan's usual week.
	Recorded bool
	// Volume is the week's choice from the weekly review. Days already have
	// their sets adjusted for it.
	Volume Volume
	// Days are the week's training days, in the order they were recorded.
	// Each is read from the version of its plan that was newest when the
	// week ended, not from the plan as edited since.
	Days []WeekDay
}

// PlannedWeeks is every week starting in [since, until) as it was planned,
// oldest first. ok is false without a plan.
//
// A week is its recorded slots, or the active plan's usual week when it was
// never recorded: the same rule as PlanSchedule, so sets and sessions are
// counted over the same days. Where they differ is the plan version. A
// schedule only needs to know which days train; this needs what they asked
// for, so each day is read from the version in force at the end of its week
// (or now, in the week still running). A plan with no version that old is
// read as it is today.
//
// A day taken lighter on the morning is not known here: the week's volume
// applies to every day of it.
func (s *Service) PlannedWeeks(ctx context.Context, user users.User, since, until, now time.Time) ([]PlannedWeek, bool, error) {
	active, err := s.repo.ActivePlan(ctx, user.ID)
	if err != nil {
		if apperr.Is(err, apperr.ErrNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}
	loc := user.Location()
	first := activity.WeekStart(since.In(loc), loc)
	stored, err := s.repo.WeeksBetween(ctx, user.ID, first, until)
	if err != nil {
		return nil, false, err
	}
	recorded := make(map[string]StoredWeek, len(stored))
	for _, w := range stored {
		recorded[w.Start.Format(time.DateOnly)] = w
	}

	latest := map[uuid.UUID]StoredPlan{active.IntakeID: active}
	missing := map[uuid.UUID]bool{}
	// versionAt is intake's plan as it stood at at. ok is false for a plan
	// that is gone.
	versionAt := func(intake uuid.UUID, at time.Time) (StoredPlan, bool, error) {
		if missing[intake] {
			return StoredPlan{}, false, nil
		}
		newest, ok := latest[intake]
		if !ok {
			found, findErr := s.repo.LatestPlanForIntake(ctx, user.ID, intake)
			if apperr.Is(findErr, apperr.ErrNotFound) {
				missing[intake] = true
				return StoredPlan{}, false, nil
			}
			if findErr != nil {
				return StoredPlan{}, false, findErr
			}
			newest, latest[intake] = found, found
		}
		// Most weeks are newer than the last edit: no second read.
		if !newest.CreatedAt.After(at) {
			return newest, true, nil
		}
		then, thenErr := s.repo.PlanForIntakeAsOf(ctx, user.ID, intake, at)
		if apperr.Is(thenErr, apperr.ErrNotFound) {
			return newest, true, nil
		}
		return then, thenErr == nil, thenErr
	}

	var out []PlannedWeek
	for start := first; start.Before(until); start = start.AddDate(0, 0, 7) {
		week := PlannedWeek{Start: start}
		slots := plan.DefaultWeek(active.Plan, active.IntakeID, 0)
		if w, ok := recorded[start.Format(time.DateOnly)]; ok {
			week.Recorded, slots = true, w.Slots
		}
		// Midday, as resolve reads it, so a daylight-saving change cannot
		// move the instant into the week before.
		if week.Volume, err = s.volumeFor(ctx, user, start.Add(12*time.Hour)); err != nil {
			return nil, false, err
		}
		asOf := start.AddDate(0, 0, 7)
		if asOf.After(now) {
			asOf = now
		}
		for _, slot := range slots {
			p, ok, versionErr := versionAt(slot.IntakeID, asOf)
			if versionErr != nil {
				return nil, false, versionErr
			}
			if !ok || slot.DayIndex < 0 || slot.DayIndex >= len(p.Plan.Days) {
				continue
			}
			day := week.Volume.Day(p.Plan.Days[slot.DayIndex])
			day.Weekday = slot.Weekday
			week.Days = append(week.Days, WeekDay{
				Slot:     slot,
				Date:     timerange.AddDays(start, plan.WeekPosition(slot.Weekday)),
				PlanID:   p.ID,
				PlanName: p.Plan.Name,
				Day:      day,
			})
		}
		out = append(out, week)
	}
	return out, true, nil
}

// PlanVersions is every version of every plan the person has had, oldest
// first, without the plan bodies.
func (s *Service) PlanVersions(ctx context.Context, userID uuid.UUID) ([]PlanVersion, error) {
	return s.repo.ListPlanVersions(ctx, userID)
}

// RecordedWeeks are the weeks recorded with a start in [since, until),
// oldest first: which plan each of their training days came from.
func (s *Service) RecordedWeeks(ctx context.Context, userID uuid.UUID, since, until time.Time) ([]StoredWeek, error) {
	return s.repo.WeeksBetween(ctx, userID, since, until)
}
