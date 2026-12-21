package tstat

import (
	"sort"
	"time"

	"github.com/NorthAIProject/north-client/internal/shared/i18n"
)

// A revision is a day the plan changed: a mark on a chart that says what
// came after it was trained under a different plan.

// Kinds of revision. Plain strings on the wire.
const (
	// RevisionGenerated is a new plan: written by the coach, or imported.
	RevisionGenerated = "generated"
	// RevisionEdited is a change to a plan already there.
	RevisionEdited = "edited"
	// RevisionSwitched is going back to following an older plan.
	RevisionSwitched = "switched"
)

// PlanVersion is one stored version of a plan: a row of workout_plans. Rows
// are never changed, so an edit is a new version with the same Plan.
type PlanVersion struct {
	// Plan identifies the plan whose version this is (its intake).
	Plan string
	Name string
	// Edited marks a version a person changed (source edited, or
	// edited_from set); Imported one read from a file.
	Edited    bool
	Imported  bool
	CreatedAt time.Time
}

// FollowedWeek is a recorded week and the plans its training days came from,
// one entry per training day.
type FollowedWeek struct {
	Start time.Time
	Plans []string
}

// main is the plan most of the week's days came from; the first named wins
// a tie. "" for a week with no training days.
func (w FollowedWeek) main() string {
	count := map[string]int{}
	best := ""
	for _, p := range w.Plans {
		count[p]++
		if best == "" || count[p] > count[best] {
			best = p
		}
	}
	return best
}

// Revision is one change of plan.
type Revision struct {
	At   time.Time
	Kind string
	// Imported marks a generated revision that was an import.
	Imported bool
	// Name is the plan's name after the change.
	Name string
}

// Revisions reads the changes of plan out of every version stored and the
// weeks recorded, oldest first.
//
// A version that was edited is an edit; any other is a new plan. Several of
// one kind to one plan on one day are one revision, the last: somebody
// swapping four exercises in a sitting changed the plan once.
//
// A switch is read from the weeks, because which plan is followed is stored
// only as it is now, with no history: a week trained mostly from a different
// plan than the recorded week before it, when that plan already existed
// through the whole of that earlier week. A plan newer than that is already
// marked by its own revision. A switch is dated to the Monday of the week
// it shows in, which can be a few days after it was made.
func Revisions(versions []PlanVersion, weeks []FollowedWeek, loc *time.Location) []Revision {
	if loc == nil {
		loc = time.UTC
	}
	versions = append([]PlanVersion(nil), versions...)
	sort.SliceStable(versions, func(i, j int) bool { return versions[i].CreatedAt.Before(versions[j].CreatedAt) })

	var out []Revision
	type slot struct{ plan, kind, day string }
	last := map[slot]int{}
	firstOf := map[string]time.Time{}
	for _, v := range versions {
		if _, ok := firstOf[v.Plan]; !ok {
			firstOf[v.Plan] = v.CreatedAt
		}
		r := Revision{At: v.CreatedAt, Kind: RevisionGenerated, Imported: v.Imported, Name: v.Name}
		if v.Edited {
			r.Kind, r.Imported = RevisionEdited, false
		}
		at := slot{v.Plan, r.Kind, v.CreatedAt.In(loc).Format(time.DateOnly)}
		if i, ok := last[at]; ok {
			out[i] = r
			continue
		}
		last[at] = len(out)
		out = append(out, r)
	}

	weeks = append([]FollowedWeek(nil), weeks...)
	sort.SliceStable(weeks, func(i, j int) bool { return weeks[i].Start.Before(weeks[j].Start) })
	prev := FollowedWeek{}
	for _, w := range weeks {
		now := w.main()
		if now == "" {
			continue
		}
		was := prev.main()
		first, known := firstOf[now]
		if was != "" && was != now && known && first.Before(prev.Start) {
			out = append(out, Revision{At: w.Start, Kind: RevisionSwitched, Name: nameAt(versions, now, w.Start)})
		}
		prev = w
	}

	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// nameAt is what plan was called at a moment: its newest version by then.
func nameAt(versions []PlanVersion, plan string, at time.Time) string {
	name := ""
	for _, v := range versions {
		if v.Plan != plan {
			continue
		}
		if name != "" && v.CreatedAt.After(at) {
			break
		}
		name = v.Name
	}
	return name
}

// RevisionsBetween is the revisions dated in [since, until].
func RevisionsBetween(revisions []Revision, since, until time.Time) []Revision {
	out := make([]Revision, 0, len(revisions))
	for _, r := range revisions {
		if !r.At.Before(since) && !r.At.After(until) {
			out = append(out, r)
		}
	}
	return out
}

// In is the revision in tag's language.
func (r Revision) In(tag string) string {
	key := "trainingstats.revision." + r.Kind
	if r.Kind == RevisionGenerated && r.Imported {
		key = "trainingstats.revision.imported"
	}
	return i18n.TranslateF(tag, key, r.Name)
}
