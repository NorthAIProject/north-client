package tstat

import (
	"sort"
	"time"

	"github.com/NorthAIProject/north-client/internal/lifts/lift"
)

// MaxRecordReps is the highest rep count a rep record is kept for: the same
// twelve past which a set stops saying anything about strength.
const MaxRecordReps = 12

// RepRecord is the heaviest working set ever done for exactly Reps reps.
type RepRecord struct {
	Reps     int
	WeightKg float64
	// On is the day it was first done.
	On time.Time
}

// RepRecords is the heaviest loaded working set at each exact rep count from
// 1 to MaxRecordReps among sets, which must all be one lift's. Fewest reps
// first; a rep count never done has no row. When the same weight was done
// for the same reps more than once, the earliest counts: the record is the
// day it was first reached.
//
// Warm-ups and bodyweight sets are left out. A drop set is work.
//
// The service reads these with one query (see the repository) rather than
// loading every set; this is the definition that query is tested against.
func RepRecords(sets []lift.Set) []RepRecord {
	best := map[int]lift.Set{}
	for _, s := range sets {
		if !s.Counts() || s.WeightKg <= 0 || s.Reps < 1 || s.Reps > MaxRecordReps {
			continue
		}
		b, seen := best[s.Reps]
		if !seen || s.WeightKg > b.WeightKg || (s.WeightKg == b.WeightKg && s.PerformedAt.Before(b.PerformedAt)) {
			best[s.Reps] = s
		}
	}
	out := make([]RepRecord, 0, len(best))
	for reps, s := range best {
		out = append(out, RepRecord{Reps: reps, WeightKg: s.WeightKg, On: s.LogDate})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Reps < out[j].Reps })
	return out
}
