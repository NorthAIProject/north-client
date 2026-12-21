package tstat

import (
	"sort"
	"time"

	"github.com/NorthAIProject/north-client/internal/horizon/forecast"
	"github.com/NorthAIProject/north-client/internal/progresschecks/progresscheck"
)

// The girths a progress check carries, in the order they are shown.
const (
	GirthWaist = "waist"
	GirthHips  = "hips"
	GirthChest = "chest"
	GirthThigh = "thigh"
	GirthArm   = "arm"
)

// Measured is one progress check's measurements and the moment they are
// dated to.
type Measured struct {
	At time.Time
	progresscheck.Measurements
}

// Girth is one girth over time, in centimetres, oldest first.
type Girth struct {
	Key    string
	Points []forecast.Point
}

// Girths is each girth's series on or after since, in the fixed order
// above. A girth nobody measured in that time is left out, so a person who
// only tracks their waist gets one chart rather than five with four empty.
func Girths(checks []Measured, since time.Time) []Girth {
	read := []struct {
		key string
		of  func(progresscheck.Measurements) *float64
	}{
		{GirthWaist, func(m progresscheck.Measurements) *float64 { return m.WaistCm }},
		{GirthHips, func(m progresscheck.Measurements) *float64 { return m.HipsCm }},
		{GirthChest, func(m progresscheck.Measurements) *float64 { return m.ChestCm }},
		{GirthThigh, func(m progresscheck.Measurements) *float64 { return m.ThighCm }},
		{GirthArm, func(m progresscheck.Measurements) *float64 { return m.ArmCm }},
	}
	out := make([]Girth, 0, len(read))
	for _, r := range read {
		g := Girth{Key: r.key}
		for _, c := range checks {
			v := r.of(c.Measurements)
			if v == nil || *v <= 0 || c.At.Before(since) {
				continue
			}
			g.Points = append(g.Points, forecast.Point{At: c.At, Value: *v})
		}
		if len(g.Points) == 0 {
			continue
		}
		sortPoints(g.Points)
		out = append(out, g)
	}
	return out
}

func sortPoints(points []forecast.Point) {
	sort.SliceStable(points, func(i, j int) bool { return points[i].At.Before(points[j].At) })
}
