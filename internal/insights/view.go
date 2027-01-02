package insights

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/FACorreiaa/go-utils/pkg/util"

	"github.com/NorthAIProject/north-client/internal/activity/activity"
	"github.com/NorthAIProject/north-client/internal/dashboard"
	"github.com/NorthAIProject/north-client/internal/goals"
	"github.com/NorthAIProject/north-client/internal/habits"
	"github.com/NorthAIProject/north-client/internal/insights/insightview"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
	"github.com/NorthAIProject/north-client/internal/shared/viz"
	"github.com/NorthAIProject/north-client/internal/workouts/workoutsummary"
)

// Chart options are built here rather than in a template, the same way
// goals/view.go does it: a templ file that constructs an ECharts option is a
// templ file nobody can test.

func buildTimelineView(ctx context.Context, data TimelineData) insightview.TimelineView {
	rows := make([]insightview.EntryRow, len(data.Entries))
	for i, e := range data.Entries {
		rows[i] = insightview.EntryRow{
			Kind:   string(e.Kind),
			Label:  kindLabel(ctx, e.Kind),
			At:     e.At,
			Title:  e.Title,
			Detail: e.Detail,
			Href:   e.Href,
			Icon:   e.Icon,
		}
	}

	// Chips in a fixed order rather than map order, so the filter row does not
	// reshuffle itself between renders of the same page.
	kinds := []dashboard.EntryKind{
		dashboard.KindCheckIn,
		dashboard.KindHydration,
		dashboard.KindSleep,
		dashboard.KindHabit,
		dashboard.KindJournal,
		dashboard.KindGoal,
		dashboard.KindGoalNote,
		dashboard.KindActivity,
		dashboard.KindFood,
		dashboard.KindCaffeine,
		dashboard.KindSupplement,
		dashboard.KindFasting,
	}
	chips := make([]insightview.FilterChip, 0, len(kinds)+1)
	chips = append(chips, insightview.FilterChip{
		Key: "", Label: i18n.T(ctx, "insights.timeline.everything"), Count: data.Total, Selected: data.Kind == "",
	})
	for _, k := range kinds {
		n := data.Counts[k]
		if n == 0 {
			continue
		}
		chips = append(chips, insightview.FilterChip{
			Key: string(k), Label: kindLabel(ctx, k), Count: n, Selected: data.Kind == string(k),
		})
	}

	return insightview.TimelineView{
		Range:    rangeView(ctx, data.Range),
		Entries:  rows,
		Chips:    chips,
		Overflow: data.Overflow,
	}
}

func buildBodyView(ctx context.Context, data BodyData) (insightview.BodyView, error) {
	loc := data.Range.Location()
	labels := bucketLabels(ctx, data.Range)

	// Both series are daily measurements, so a bucket wider than a day holds
	// their average rather than their sum: a week of eight-hour nights is an
	// eight-hour week, and the axis has to keep its meaning across ranges.
	waterPoints := make([]point, 0, len(data.Hydration))
	totalWaterML := 0
	for _, d := range data.Hydration {
		waterPoints = append(waterPoints, point{At: timerange.DayOf(d.Date, loc), Value: float64(d.TotalML)})
		totalWaterML += d.TotalML
	}
	water := bucketedMean(data.Range, waterPoints)

	sleepPoints := make([]point, 0, len(data.Nights))
	for _, n := range data.Nights {
		sleepPoints = append(sleepPoints, point{
			At:    timerange.DayOf(n.LocalDate, loc),
			Value: float64(n.DurationMinutes) / 60,
		})
	}
	sleepHours := bucketedMean(data.Range, sleepPoints)

	view := insightview.BodyView{
		Range:        rangeView(ctx, data.Range),
		WaterChart:   viz.Bar("insights-body-water", i18n.T(ctx, "insights.body.chart.water"), labels, water),
		SleepChart:   viz.SingleLine("insights-body-sleep", i18n.T(ctx, "insights.body.chart.sleep"), labels, sleepHours, nil, nil),
		TotalWaterML: totalWaterML,
		Nights:       len(data.Nights),
		AvgSleep:     data.SleepTrend.AverageMinutes,
		AvgQuality:   data.SleepTrend.AverageQuality,
		QualityCount: data.SleepTrend.QualityCount,
		HasWater:     anyPositive(water),
		HasSleep:     len(data.Nights) > 0,
	}

	if len(data.Habits) > 0 {
		rows := make([]insightview.HabitRow, 0, len(data.Habits))
		for _, st := range data.Habits {
			rate := 0
			if st.Scheduled > 0 {
				rate = st.Kept * 100 / st.Scheduled
			}
			rows = append(rows, insightview.HabitRow{
				Name: st.Habit.Name, Kept: st.Kept, Scheduled: st.Scheduled,
				Streak: st.Streak, Rate: rate,
			})
		}
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].Rate > rows[j].Rate })

		gauge, err := option(viz.GaugeOptionJSON(i18n.T(ctx, "insights.body.chart.adherence"), habitAdherence(data.Habits)))
		if err != nil {
			return insightview.BodyView{}, err
		}
		view.Habits = rows
		view.HabitGauge = gauge
		view.HasHabits = true
	}

	return view, nil
}

func buildMindView(ctx context.Context, data MindData) (insightview.MindView, error) {
	loc := data.Range.Location()
	buckets := data.Range.Buckets()
	labels := bucketLabels(ctx, data.Range)

	mood, energy := moodEnergyBuckets(data)
	cells := make([]viz.HeatmapCell, len(buckets))

	journalPoints := make([]point, 0, len(data.Journal))
	for _, e := range data.Journal {
		journalPoints = append(journalPoints, point{At: e.CreatedAt.In(loc), Value: 1})
	}
	journalCount := bucketed(data.Range, journalPoints)

	for i := range buckets {
		cells[i] = viz.HeatmapCell{Label: labels[i], Value: mood[i]}
	}

	heatmap, err := option(viz.HeatmapJSON(i18n.T(ctx, "insights.mind.chart.mood"), cells))
	if err != nil {
		return insightview.MindView{}, err
	}

	avgMood, avgEnergy, rated := averageMoodEnergy(mood, energy)

	return insightview.MindView{
		Range:        rangeView(ctx, data.Range),
		MoodChart:    viz.MoodEnergyLine("insights-mind-mood", labels, mood, energy),
		JournalChart: viz.Bar("insights-mind-journal", i18n.T(ctx, "insights.mind.chart.entries"), labels, journalCount),
		MoodHeatmap:  heatmap,
		CheckInCount: rated,
		JournalCount: len(data.Journal),
		AvgMood:      avgMood,
		AvgEnergy:    avgEnergy,
		HasCheckIns:  rated > 0,
		HasJournal:   len(data.Journal) > 0,
	}, nil
}

func buildProgressView(ctx context.Context, data ProgressData) (insightview.ProgressView, error) {
	loc := data.Range.Location()
	labels := bucketLabels(ctx, data.Range)

	notePoints := make([]point, 0, len(data.Notes))
	for _, n := range data.Notes {
		notePoints = append(notePoints, point{At: n.CreatedAt.In(loc), Value: 1})
	}
	notes := bucketed(data.Range, notePoints)

	var (
		active      int
		progressSum int
		progressN   int
		rows        []insightview.GoalRow
	)
	for _, g := range data.Active {
		if !g.IsActive() {
			continue
		}
		active++
		pct, ok := g.Progress()
		if ok {
			progressSum += pct
			progressN++
		}
		rows = append(rows, insightview.GoalRow{
			ID: g.ID.String(), Title: g.Title, Progress: pct, HasProgress: ok,
			Deadline: g.Deadline(), Overdue: g.Overdue(),
		})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Progress > rows[j].Progress })

	segments := goalStatusSegments(ctx, data.Active)
	donut, err := option(viz.DonutOptionJSON(segments))
	if err != nil {
		return insightview.ProgressView{}, err
	}

	avg := 0
	if progressN > 0 {
		avg = progressSum / progressN
	}

	return insightview.ProgressView{
		Range:       rangeView(ctx, data.Range),
		Goals:       rows,
		NotesChart:  viz.Bar("insights-progress-notes", i18n.T(ctx, "insights.progress.chart.updates"), labels, notes),
		StatusDonut: donut,
		HasDonut:    len(segments) > 0,
		ActiveCount: active,
		AvgProgress: avg,
		Overdue:     data.Overdue,
		Streak:      data.Streak,
		NoteCount:   len(data.Notes),
		OpenedCount: len(data.Opened),
		HasNotes:    len(data.Notes) > 0,
	}, nil
}

func buildTrainingView(ctx context.Context, data TrainingData) (insightview.TrainingView, error) {
	loc := data.Range.Location()
	labels := bucketLabels(ctx, data.Range)
	burnPoints := make([]point, 0, len(data.Sessions))

	var (
		totalSeconds int
		rows         []insightview.SessionRow
	)
	for _, sess := range data.Sessions {
		if sess.EndedAt == nil {
			continue
		}
		ended := sess.EndedAt.In(loc)
		if sess.CaloriesBurned != nil {
			burnPoints = append(burnPoints, point{At: ended, Value: *sess.CaloriesBurned})
		}

		name := sessionName(sess)

		seconds := int(sess.EndedAt.Sub(sess.StartedAt).Seconds()) - sess.TotalPausedSeconds
		if seconds < 0 {
			seconds = 0
		}
		totalSeconds += seconds

		kcal := util.Val(sess.CaloriesBurned)
		rows = append(rows, insightview.SessionRow{
			Name: name, At: ended, Duration: formatDuration(seconds), Calories: kcal,
		})
	}

	// Calories are a total, not a daily measurement, so a wider bucket sums.
	burn := bucketed(data.Range, burnPoints)

	segments := sessionKindSegments(data.Sessions)
	donut, err := option(viz.DonutOptionJSON(segments))
	if err != nil {
		return insightview.TrainingView{}, err
	}

	return insightview.TrainingView{
		Range:        rangeView(ctx, data.Range),
		Sessions:     rows,
		BurnChart:    viz.Bar("insights-training-burn", "kcal", labels, burn),
		KindDonut:    donut,
		HasDonut:     len(segments) > 0,
		Calories:     data.Calories,
		Delta:        deltaView(data.Calories, data.Prior),
		SessionCount: len(rows),
		TotalTime:    formatDuration(totalSeconds),
		HasSessions:  len(rows) > 0,
		Lifting:      buildLiftingView(ctx, data.Lifts),
		Plan:         buildPlanAdherence(ctx, data),
		Recap:        buildRecap(ctx, data),
	}, nil
}

func buildPlanAdherence(ctx context.Context, data TrainingData) insightview.PlanAdherenceView {
	if !data.HasPlan {
		return insightview.PlanAdherenceView{}
	}
	week := workoutsummary.NewWeek(data.Week, data.Now)
	week.Sentence = weekSentence(ctx, data.Week)
	return insightview.PlanAdherenceView{
		HasPlan:  true,
		Week:     week,
		Done:     data.Adherence.Done,
		Planned:  data.Adherence.Planned,
		Sentence: adherenceSentence(ctx, data.Adherence),
	}
}

// weekSentence is this week's plan in the reader's language. It says what
// activity.ThisWeek's English Sentence says, which the coach keeps reading.
func weekSentence(ctx context.Context, a activity.Adherence) string {
	switch {
	case a.Planned == 0:
		return ""
	case a.Planned == 1 && a.Done == 1:
		return i18n.T(ctx, "insights.plan.week.done.one")
	case a.Done == a.Planned:
		return i18n.Tf(ctx, "insights.plan.week.done.many", a.Planned)
	case a.Planned == 1:
		return i18n.Tf(ctx, "insights.plan.week.partial.one", a.Done)
	default:
		return i18n.Tf(ctx, "insights.plan.week.partial.many", a.Done, a.Planned)
	}
}

// adherenceSentence is activity.PlanAdherence's Sentence over the selected
// range, in the reader's language.
func adherenceSentence(ctx context.Context, a activity.Adherence) string {
	switch a.Planned {
	case 0:
		return ""
	case 1:
		return i18n.Tf(ctx, "insights.plan.range.one", a.Done)
	default:
		return i18n.Tf(ctx, "insights.plan.range.many", a.Done, a.Planned)
	}
}

func buildRecap(ctx context.Context, data TrainingData) *workoutsummary.Recap {
	if !data.HasRecap {
		return nil
	}
	return util.Ptr(workoutsummary.NewRecap(ctx, "insights-training-recap", data.Recap, data.Range.Location()))
}

// The helpers below hold the numbers behind the gauges and donuts. The page
// turns them into ECharts options and the API sends them as they are, so both
// clients show the same split without anyone parsing a chart config.

// habitAdherence is kept over scheduled across every habit, 0-100.
func habitAdherence(stats []habits.Stats) int {
	kept, scheduled := 0, 0
	for _, st := range stats {
		kept += st.Kept
		scheduled += st.Scheduled
	}
	if scheduled == 0 {
		return 0
	}
	return kept * 100 / scheduled
}

// moodEnergyBuckets places each check-in in its bucket. Zero means no
// check-in, since both scales start at one.
func moodEnergyBuckets(data MindData) (mood, energy []int) {
	loc := data.Range.Location()
	buckets := data.Range.Buckets()
	mood = make([]int, len(buckets))
	energy = make([]int, len(buckets))
	for _, c := range data.CheckIns {
		if i := data.Range.Index(buckets, timerange.DayOf(c.LocalDate, loc)); i >= 0 {
			mood[i] = c.Mood
			energy[i] = c.Energy
		}
	}
	return mood, energy
}

// goalStatusSegments counts goals by status, in the order each status first
// appears.
func goalStatusSegments(ctx context.Context, gs []goals.Goal) []viz.DonutSegment {
	byStatus := map[string]int{}
	var order []string
	for _, g := range gs {
		if byStatus[g.Status] == 0 {
			order = append(order, g.Status)
		}
		byStatus[g.Status]++
	}
	segments := make([]viz.DonutSegment, 0, len(order))
	for _, st := range order {
		segments = append(segments, viz.DonutSegment{Label: statusLabel(ctx, st), Value: byStatus[st]})
	}
	return segments
}

// sessionKindSegments counts finished sessions by activity name.
func sessionKindSegments(sessions []activity.Session) []viz.DonutSegment {
	byKind := map[string]int{}
	var order []string
	for _, sess := range sessions {
		if sess.EndedAt == nil {
			continue
		}
		name := sessionName(sess)
		if byKind[name] == 0 {
			order = append(order, name)
		}
		byKind[name]++
	}
	segments := make([]viz.DonutSegment, 0, len(order))
	for _, k := range order {
		segments = append(segments, viz.DonutSegment{Label: k, Value: byKind[k]})
	}
	return segments
}

func sessionName(sess activity.Session) string {
	if met, ok := activity.LookupMET(sess.ActivityCode); ok {
		return met.Name
	}
	return sess.ActivityCode
}

func rangeView(ctx context.Context, rg timerange.Range) insightview.RangeView {
	all := timerange.All(rg.Location())
	options := make([]insightview.RangeOption, len(all))
	for i, r := range all {
		options[i] = insightview.RangeOption{Key: r.Key, Label: rangeLabel(ctx, r), Selected: r.Key == rg.Key}
	}
	return insightview.RangeView{Key: rg.Key, Label: rangeLabel(ctx, rg), Options: options}
}

// rangeLabel names a range in the reader's language. A range with no selector
// key — an explicit span — has no catalogue entry and keeps its own label.
func rangeLabel(ctx context.Context, rg timerange.Range) string {
	if rg.Key == "" {
		return rg.Label
	}
	return translated(ctx, rg.LabelKey(), rg.Label)
}

// kindLabel names a timeline entry kind in the reader's language, with the
// same words the dashboard feed uses.
func kindLabel(ctx context.Context, k dashboard.EntryKind) string {
	return k.LabelIn(ctx)
}

// translated is the catalogue's word for key, or fallback when the catalogue
// has none. For keys built from data — a kind, a muscle, a surface — where a
// new value must read as its own name rather than as "insights.kind.x".
func translated(ctx context.Context, key, fallback string) string {
	if s := i18n.T(ctx, key); s != key {
		return s
	}
	return fallback
}

// deltaView mirrors the dashboard's rule: no prior window means no claim.
func deltaView(current, prior float64) insightview.DeltaView {
	if prior == 0 {
		return insightview.DeltaView{}
	}
	pct := (current - prior) / prior * 100
	dir := 0
	switch {
	case current > prior:
		dir = 1
	case current < prior:
		dir = -1
	}
	return insightview.DeltaView{Pct: pct, Direction: dir, HasPrior: true}
}

// option runs an ECharts builder and decodes it in one step, since every
// caller here does exactly that and the two-step form triples the error
// handling.
func option(raw []byte, err error) (map[string]any, error) {
	if err != nil {
		return nil, err
	}
	return viz.UnmarshalOption(raw)
}

func averageMoodEnergy(mood, energy []int) (float64, float64, int) {
	var sumMood, sumEnergy, n int
	for i := range mood {
		if mood[i] <= 0 {
			continue
		}
		sumMood += mood[i]
		sumEnergy += energy[i]
		n++
	}
	if n == 0 {
		return 0, 0, 0
	}
	return float64(sumMood) / float64(n), float64(sumEnergy) / float64(n), n
}

func anyPositive(values []float64) bool {
	for _, v := range values {
		if v > 0 {
			return true
		}
	}
	return false
}

func statusLabel(ctx context.Context, status string) string {
	switch status {
	case "active", "achieved", "paused", "abandoned":
		return i18n.T(ctx, "insights.status."+status)
	default:
		return status
	}
}

func formatDuration(seconds int) string {
	d := time.Duration(seconds) * time.Second
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	if h == 0 {
		return fmt.Sprintf("%dm", m)
	}
	if m == 0 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh %dm", h, m)
}
