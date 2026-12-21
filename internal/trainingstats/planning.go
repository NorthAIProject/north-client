package trainingstats

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/NorthAIProject/north-client/internal/activity/activity"
	"github.com/NorthAIProject/north-client/internal/lifts/lift"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
	"github.com/NorthAIProject/north-client/internal/trainingstats/tstat"
	"github.com/NorthAIProject/north-client/internal/users"
	"github.com/NorthAIProject/north-client/internal/workouts"
	"github.com/NorthAIProject/north-client/internal/workouts/plan"
)

// What the plan asked for, week by week, in the shapes tstat counts in. The
// balance and plan blocks both read it, so a week's planned sets are the
// same number on both.

// weekStarts is the n most recent weeks, oldest first, ending with the week
// containing now. Weeks are the person's own (activity.WeekStart).
func weekStarts(now time.Time, loc *time.Location, n int) []time.Time {
	current := activity.WeekStart(now, loc)
	out := make([]time.Time, n)
	for i := range out {
		out[i] = current.AddDate(0, 0, -7*(n-1-i))
	}
	return out
}

// planning is the plan over a stretch of weeks.
type planning struct {
	// has is false for somebody who has never had a plan.
	has bool
	// firstAt is when their first plan was written. No week that ended
	// before it had a plan.
	firstAt  time.Time
	versions []workouts.PlanVersion
	weeks    map[string]workouts.PlannedWeek
	look     lookup
}

// planned reads the plan over the weeks starting in [since, until). slugs
// are the logged exercises whose muscles the caller also wants looked up.
func (s *Service) planned(ctx context.Context, user users.User, since, until, now time.Time, slugs []string) (planning, error) {
	out := planning{weeks: map[string]workouts.PlannedWeek{}}
	if s.src.Plans != nil {
		versions, err := s.src.Plans.PlanVersions(ctx, user.ID)
		if err != nil {
			return planning{}, err
		}
		if len(versions) > 0 {
			weeks, ok, err := s.src.Plans.PlannedWeeks(ctx, user, since, until, now)
			if err != nil {
				return planning{}, err
			}
			out.has, out.versions, out.firstAt = ok, versions, versions[0].CreatedAt
			for _, w := range weeks {
				out.weeks[tstat.WeekKey(w.Start)] = w
			}
		}
	}
	look, err := s.lookup(ctx, slugs, out.weeks)
	if err != nil {
		return planning{}, err
	}
	out.look = look
	return out, nil
}

// covers reports whether the week starting on start had a plan: one had
// been written before the week was over.
func (p planning) covers(start time.Time) bool {
	return p.has && p.firstAt.Before(start.AddDate(0, 0, 7))
}

// exercises is what the week starting on start asked for, on its training
// days from the day from on. Nil for a week with no plan.
func (p planning) exercises(start, from time.Time) []tstat.PlannedExercise {
	if !p.covers(start) {
		return nil
	}
	out := []tstat.PlannedExercise{}
	for _, d := range p.weeks[tstat.WeekKey(start)].Days {
		if d.Date.Before(from) {
			continue
		}
		for _, e := range d.Day.Exercises {
			out = append(out, p.look.exercise(e))
		}
	}
	return out
}

// lookup is what the catalogue knows about the exercises in play: the slug
// a typed name means, and each slug's muscles, prime mover first.
type lookup struct {
	slugs     map[string]string
	primary   map[string][]string
	secondary map[string][]string
}

// lookup reads the catalogue once for the logged slugs and for everything
// the planned weeks name. Without a catalogue wired, nothing is known and
// each exercise keeps only what its plan says.
func (s *Service) lookup(ctx context.Context, slugs []string, weeks map[string]workouts.PlannedWeek) (lookup, error) {
	out := lookup{slugs: map[string]string{}, primary: map[string][]string{}, secondary: map[string][]string{}}
	var names []string
	seen := map[string]bool{}
	for _, w := range weeks {
		for _, d := range w.Days {
			for _, e := range d.Day.Exercises {
				if e.CatalogSlug != "" {
					slugs = append(slugs, e.CatalogSlug)
				}
				for _, name := range []string{e.Name, e.Substitute} {
					// A coach-written exercise names its slug; only its
					// substitute, and an imported exercise, need matching.
					if name == "" || seen[name] || (name == e.Name && e.CatalogSlug != "") {
						continue
					}
					seen[name] = true
					names = append(names, name)
				}
			}
		}
	}
	sort.Strings(names)
	if s.src.Names != nil && len(names) > 0 {
		matched, err := s.src.Names.MatchExercises(ctx, names)
		if err != nil {
			return lookup{}, err
		}
		for name, slug := range matched {
			out.slugs[name] = slug
			slugs = append(slugs, slug)
		}
	}
	if s.src.Catalog != nil && len(slugs) > 0 {
		found, err := s.src.Catalog.Resolve(ctx, slugs)
		if err != nil {
			return lookup{}, err
		}
		for slug, e := range found {
			out.primary[slug], out.secondary[slug] = e.Primary, e.Secondary
		}
	}
	return out, nil
}

// exercise is a plan exercise as tstat counts it. Its muscles are the plan's
// own; a plan that lists none (an imported one, or one older than the
// muscle fields) takes the catalogue's, by slug or by what its name
// matches. One neither knows stays unmapped.
func (l lookup) exercise(e plan.Exercise) tstat.PlannedExercise {
	slug := e.CatalogSlug
	if slug == "" {
		slug = l.slugs[e.Name]
	}
	out := tstat.PlannedExercise{
		Key:  lift.KeyFor(e.CatalogSlug, e.Name),
		Sets: e.Sets, Primary: e.Primary, Secondary: e.Secondary,
	}
	for _, k := range []string{slug, nameKey(e.Name), nameKey(e.Substitute), l.slugs[e.Substitute]} {
		if k != "" && k != out.Key {
			out.Also = append(out.Also, k)
		}
	}
	if !out.Mapped() {
		out.Primary, out.Secondary = l.primary[slug], l.secondary[slug]
	}
	return out
}

// primaryOf is the primary muscles of a logged exercise, prime mover first.
// The catalogue's order when it is wired; otherwise the muscles the set
// counts fully toward, in plan.MuscleGroups order, which is stable if not
// always the prime mover.
func (l lookup) primaryOf(slug string, weights lift.Weights) []string {
	if p := l.primary[slug]; len(p) > 0 {
		return p
	}
	var out []string
	for _, m := range plan.MuscleGroups {
		if weights[slug][m] == 1 {
			out = append(out, m)
		}
	}
	return out
}

func nameKey(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// revisions reads every change of plan, oldest first. versions may be nil,
// in which case they are read.
func (s *Service) revisions(ctx context.Context, user users.User, versions []workouts.PlanVersion, since, until time.Time) ([]tstat.Revision, error) {
	if s.src.Plans == nil {
		return nil, nil
	}
	if versions == nil {
		var err error
		if versions, err = s.src.Plans.PlanVersions(ctx, user.ID); err != nil {
			return nil, err
		}
	}
	if len(versions) == 0 {
		return nil, nil
	}
	// A switch shows as a difference from the recorded week before, so the
	// weeks are read from a little before the window.
	loc := user.Location()
	recorded, err := s.src.Plans.RecordedWeeks(ctx, user.ID, activity.WeekStart(since, loc).AddDate(0, 0, -28), until)
	if err != nil {
		return nil, err
	}
	history := make([]tstat.PlanVersion, 0, len(versions))
	for _, v := range versions {
		history = append(history, tstat.PlanVersion{
			Plan: v.IntakeID.String(), Name: v.Name, CreatedAt: v.CreatedAt,
			Edited:   v.Source == workouts.SourceEdited || v.EditedFrom != nil,
			Imported: v.Source == workouts.SourceImported,
		})
	}
	followed := make([]tstat.FollowedWeek, 0, len(recorded))
	for _, w := range recorded {
		week := tstat.FollowedWeek{Start: time.Date(w.Start.Year(), w.Start.Month(), w.Start.Day(), 0, 0, 0, 0, loc)}
		for _, slot := range w.Slots {
			week.Plans = append(week.Plans, slot.IntakeID.String())
		}
		followed = append(followed, week)
	}
	return tstat.RevisionsBetween(tstat.Revisions(history, followed, loc), since, until), nil
}

// between is the stretch [since, until) as a range, for the slices that
// read by one.
func between(since, until time.Time) timerange.Range { return timerange.Between(since, until) }
