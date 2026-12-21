package trainingstats

import (
	"context"
	"time"

	"github.com/NorthAIProject/north-client/internal/activity/activity"
	"github.com/NorthAIProject/north-client/internal/horizon/forecast"
	"github.com/NorthAIProject/north-client/internal/lifts/lift"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
	"github.com/NorthAIProject/north-client/internal/trainingstats/tstat"
	"github.com/NorthAIProject/north-client/internal/users"
)

const (
	// NeedPlan is the need for a training plan, and NeedPlanWeeks for a
	// first finished week on one.
	NeedPlan      = "plan"
	NeedPlanWeeks = "plan_weeks"
)

// PlanStats is the plan block: the plan against what was done, by week.
type PlanStats struct {
	Location *time.Location
	// HasPlan is false for somebody who has never had a plan.
	HasPlan bool
	// Weeks are the weeks asked for, oldest first, ending with the week
	// still running. Empty without a plan.
	Weeks []tstat.PlanWeek
	// Total adds up the weeks that count: finished, with a plan that asked
	// for something.
	Total     tstat.Adherence
	Revisions []tstat.Revision
}

// Ready reports whether a week has been counted.
func (p PlanStats) Ready() bool { return p.HasPlan && p.Total.WeeksCounted > 0 }

// Needs is what is missing when the block is not ready.
func (p PlanStats) Needs() []forecast.Need {
	switch {
	case p.Ready():
		return nil
	case !p.HasPlan:
		return []forecast.Need{{Code: NeedPlan, Have: 0, Want: 1}}
	default:
		return []forecast.Need{{Code: NeedPlanWeeks, Have: 0, Want: 1}}
	}
}

// Read is what the block's one-line read is chosen from.
func (p PlanStats) Read() tstat.PlanRead {
	return tstat.PlanRead{HasPlan: p.HasPlan, Adherence: p.Total}
}

// Plan is the plan against what was done over the last weeks weeks, the
// running one included.
//
// Sessions are counted by activity.PlanAdherence over the schedule the
// insights page counts by, a week at a time, so a stretch of weeks here adds
// up to what that page shows for the same days. Three things differ on
// purpose. Nothing is recorded by looking. A week that ended before the
// first plan was written has no plan, where the schedule would lay today's
// plan back over it. And the week the first plan was written in is counted
// from the day it was written.
func (s *Service) Plan(ctx context.Context, user users.User, weeks int) (PlanStats, error) {
	sets, _, now, err := s.src.Lifts.History(ctx, user)
	if err != nil {
		return PlanStats{}, err
	}
	loc := user.Location()
	out := PlanStats{Location: loc}
	starts := weekStarts(now, loc, weeks)

	rows, plan, err := s.planWeeks(ctx, user, sets, starts, now)
	if err != nil || rows == nil {
		return out, err
	}
	out.HasPlan, out.Weeks = true, rows
	out.Total = tstat.Summarize(out.Weeks)
	out.Revisions, err = s.revisions(ctx, user, plan.versions, starts[0], now)
	return out, err
}

// planWeeks is the plan against what was done in each of the weeks starting
// on starts (consecutive Mondays, oldest first). Nil without a plan.
func (s *Service) planWeeks(ctx context.Context, user users.User, sets []lift.Set, starts []time.Time, now time.Time) ([]tstat.PlanWeek, planning, error) {
	if len(starts) == 0 {
		return nil, planning{}, nil
	}
	loc := user.Location()
	current := activity.WeekStart(now, loc)
	end := starts[len(starts)-1].AddDate(0, 0, 7)

	plan, err := s.planned(ctx, user, starts[0], end, now, nil)
	if err != nil || !plan.has {
		return nil, plan, err
	}
	schedule, ok, err := s.src.Plans.RecordedSchedule(ctx, user, between(starts[0], end))
	if err != nil || !ok {
		return nil, plan, err
	}

	var sessions []activity.Session
	if s.src.Sessions != nil {
		// A named session can finish its plan day up to six days after it
		// started, so the sessions read reach a week either side, as
		// activity.Service.PlanAdherence reads them.
		sessions, err = s.src.Sessions.ListBetween(ctx, user.ID, between(starts[0].AddDate(0, 0, -7), end.AddDate(0, 0, 7)))
		if err != nil {
			return nil, plan, err
		}
	}

	written := timerange.StartOfDay(plan.firstAt.In(loc))
	out := make([]tstat.PlanWeek, 0, len(starts))
	for _, start := range starts {
		week := tstat.PlanWeek{Start: start, Complete: start.Before(current)}
		if plan.covers(start) {
			week.HasPlan = true
			from, until := start, start.AddDate(0, 0, 7)
			if written.After(from) {
				from = written
			}
			counted := activity.PlanAdherence(schedule, sessions, loc, from, until)
			week.Planned, week.Done = counted.Planned, counted.Done
			var logged []lift.Set
			for _, set := range sets {
				if !set.PerformedAt.Before(from) && set.PerformedAt.Before(until) && !set.PerformedAt.After(now) {
					logged = append(logged, set)
				}
			}
			week.SetsPrescribed, week.SetsDone = tstat.SetsDone(plan.exercises(start, from), logged)
		}
		out = append(out, week)
	}
	return out, plan, nil
}
