package progresscheck_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/NorthAIProject/north-client/internal/progresschecks/bodycomp"
	"github.com/NorthAIProject/north-client/internal/progresschecks/progresscheck"
)

func TestBodyFatReplyProblem(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		reply progresscheck.BodyFatReply
		bad   bool
	}{
		"a range":                 {progresscheck.BodyFatReply{Quality: "usable", LowPct: 18, HighPct: 21}, false},
		"upside down":             {progresscheck.BodyFatReply{Quality: "usable", LowPct: 21, HighPct: 18}, true},
		"a single point":          {progresscheck.BodyFatReply{Quality: "limited", LowPct: 20, HighPct: 20}, true},
		"usable without numbers":  {progresscheck.BodyFatReply{Quality: "usable"}, true},
		"a quality of its own":    {progresscheck.BodyFatReply{Quality: "great", LowPct: 18, HighPct: 21}, true},
		"rejected, no numbers":    {progresscheck.BodyFatReply{Quality: "rejected"}, false},
		"rejected with a number":  {progresscheck.BodyFatReply{Quality: "rejected", LowPct: 20, HighPct: 20}, false},
		"out of bounds, in order": {progresscheck.BodyFatReply{Quality: "usable", LowPct: 1, HighPct: 4}, false},
	} {
		if got := tt.reply.Problem(); (got != nil) != tt.bad {
			t.Errorf("%s: problem = %v, want one: %v", name, got, tt.bad)
		}
	}
}

func TestJudgeWidensToWhatTheServerKnows(t *testing.T) {
	t.Parallel()
	front, both := []progresscheck.Pose{progresscheck.Front}, []progresscheck.Pose{progresscheck.Front, progresscheck.Side}
	noFront := []progresscheck.Pose{progresscheck.Side, progresscheck.Back}
	reply := func(low, high float64, change ...func(*progresscheck.BodyFatReply)) progresscheck.BodyFatReply {
		r := progresscheck.BodyFatReply{Quality: "usable", Lighting: "neutral", Confidence: "moderate", LowPct: low, HighPct: high}
		for _, c := range change {
			c(&r)
		}
		return r
	}
	light := func(l string) func(*progresscheck.BodyFatReply) {
		return func(r *progresscheck.BodyFatReply) { r.Lighting = l }
	}

	tests := []struct {
		name      string
		reply     progresscheck.BodyFatReply
		poses     []progresscheck.Pose
		pose      progresscheck.PoseState
		low, high float64
		quality   progresscheck.Quality
	}{
		{"two photos keep three points", reply(18, 21), both, progresscheck.Relaxed, 18, 21, progresscheck.Usable},
		{"two photos, too narrow", reply(19, 20), both, progresscheck.Relaxed, 18, 21, progresscheck.Usable},
		{"one photo needs four", reply(18, 21), front, progresscheck.Relaxed, 17.5, 21.5, progresscheck.Usable},
		{"two without the front count as one", reply(18, 21), noFront, "", 17.5, 21.5, progresscheck.Usable},
		{"a wider range is left alone", reply(15, 25), both, "", 15, 25, progresscheck.Usable},
		{"flexed is limited", reply(18, 21), both, progresscheck.Flexed, 16.5, 22.5, progresscheck.Limited},
		{"harsh light is limited", reply(18, 21, light("harsh_downlight")), both, "", 16.5, 22.5, progresscheck.Limited},
		{"dim light is limited", reply(18, 21, light("dim")), both, "", 16.5, 22.5, progresscheck.Limited},
		{"backlight is limited", reply(18, 21, light("backlit")), both, "", 16.5, 22.5, progresscheck.Limited},
		{"light nobody could tell is not", reply(18, 21, light("moody")), both, "", 18, 21, progresscheck.Usable},
		{"low confidence is limited", reply(18, 21, func(r *progresscheck.BodyFatReply) { r.Confidence = "low" }), both, "", 16.5, 22.5, progresscheck.Limited},
		{"moved up from the floor", reply(3, 5), both, progresscheck.Flexed, 3, 9, progresscheck.Limited},
		{"moved down from the ceiling", reply(63, 65), front, "", 61, 65, progresscheck.Usable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, rejected := tt.reply.Judge(tt.poses, tt.pose)
			if rejected != nil || got == nil {
				t.Fatalf("rejected: %+v", rejected)
			}
			if got.Range != (bodycomp.Range{Low: tt.low, High: tt.high}) || got.Quality != tt.quality {
				t.Errorf("got %v–%v %s, want %v–%v %s", got.Low, got.High, got.Quality, tt.low, tt.high, tt.quality)
			}
			if p := got.Photo(); p.Limited != (tt.quality == progresscheck.Limited) {
				t.Errorf("composition reads limited = %v", p.Limited)
			}
		})
	}
}

func TestJudgeRejects(t *testing.T) {
	t.Parallel()
	both := []progresscheck.Pose{progresscheck.Front, progresscheck.Side}
	for name, r := range map[string]progresscheck.BodyFatReply{
		"below three":     {Quality: "usable", LowPct: 2.5, HighPct: 8},
		"above sixtyfive": {Quality: "usable", LowPct: 55, HighPct: 66},
	} {
		got, rejected := r.Judge(both, "")
		if got != nil || rejected == nil || !slices.Equal(rejected.Reasons, []string{progresscheck.RejectedNotReadable}) {
			t.Errorf("%s: %+v, %+v", name, got, rejected)
		}
	}

	got, rejected := progresscheck.BodyFatReply{
		Quality: "rejected", LowPct: 18, HighPct: 21,
		RejectionReasons: []string{"too_dark", "ugly", "too_dark"},
		RetakeTips:       []string{" Face a window. ", "", "b", "c", "d", strings.Repeat("x", 900)},
	}.Judge(both, "")
	if got != nil {
		t.Fatalf("rejected photos gave %v–%v", got.Low, got.High)
	}
	if !slices.Equal(rejected.Reasons, []string{"too_dark"}) || !slices.Equal(rejected.Tips, []string{"Face a window.", "b", "c"}) {
		t.Errorf("rejection = %+v", rejected)
	}
}
