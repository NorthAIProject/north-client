// Package day composes "My Day": one local date, read across every slice that
// records something about it — food, water, sleep, movement, the body — and
// laid out as a timeline beside a grid of cards.
//
// It owns one table, day_rules, the standing intentions a day is read against
// ("kitchen closes 20:00"). Everything else it reads through the owning
// slice's service, exactly as the dashboard does.
package day

import (
	"context"
	"math"
	"time"

	"github.com/FACorreiaa/go-utils/pkg/util"
	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/activity/activity"
	"github.com/NorthAIProject/north-client/internal/biometrics/biometric"
	"github.com/NorthAIProject/north-client/internal/caffeine"
	caffeinecalc "github.com/NorthAIProject/north-client/internal/caffeine/caffeine"
	"github.com/NorthAIProject/north-client/internal/calculator"
	"github.com/NorthAIProject/north-client/internal/checkins/checkin"
	"github.com/NorthAIProject/north-client/internal/dashboard"
	"github.com/NorthAIProject/north-client/internal/day/day"
	"github.com/NorthAIProject/north-client/internal/fasting"
	"github.com/NorthAIProject/north-client/internal/fasting/fast"
	"github.com/NorthAIProject/north-client/internal/health"
	"github.com/NorthAIProject/north-client/internal/hydration"
	"github.com/NorthAIProject/north-client/internal/meals"
	"github.com/NorthAIProject/north-client/internal/milestones"
	"github.com/NorthAIProject/north-client/internal/preferences"
	"github.com/NorthAIProject/north-client/internal/screentime"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/lifecycle"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
	"github.com/NorthAIProject/north-client/internal/sleep"
	"github.com/NorthAIProject/north-client/internal/soreness"
	"github.com/NorthAIProject/north-client/internal/supplements"
	"github.com/NorthAIProject/north-client/internal/supplements/supplement"
	"github.com/NorthAIProject/north-client/internal/users"
)

// Health metric names this page reads. The device-side names are the contract
// with the iOS sync (north-ios HealthPayload) and with bridge apps.
const (
	metricActiveCalories  = "active_calories"
	metricExerciseMinutes = "exercise_minutes"
	metricStandHours      = "stand_hours"
	metricDaylight        = "time_in_daylight"
	metricRestingHR       = "resting_heart_rate"
	metricDietaryWater    = "dietary_water"
	metricDietaryEnergy   = "dietary_energy"
	metricDietaryProtein  = "dietary_protein"
	metricDietaryCarbs    = "dietary_carbs"
	metricDietaryFat      = "dietary_fat"
	metricBodyMass        = "body_mass"
	metricScreenMinutes   = "screen_minutes"
	metricSystolic        = "bp_systolic"
	metricDiastolic       = "bp_diastolic"

	// baselineDays is how far back "usual" reaches for HRV and resting heart
	// rate. Two weeks smooths a bad night without hiding a real trend.
	baselineDays = 14
)

// The slices this page reads, each narrowed to what it needs. Small local
// interfaces rather than the concrete services, so the tests can hand in a
// fake without a database behind every one of them.
type (
	Hydration interface {
		DaysBetween(ctx context.Context, user users.User, rg timerange.Range) ([]hydration.Day, error)
	}
	Sleep interface {
		ListBetween(ctx context.Context, user users.User, rg timerange.Range) ([]sleep.Log, error)
	}
	Food interface {
		Day(ctx context.Context, userID uuid.UUID, date time.Time) ([]meals.FoodLogEntry, error)
	}
	MacroGoals interface {
		Current(ctx context.Context, userID uuid.UUID) (calculator.MacroPlan, error)
	}
	Biometrics interface {
		Current(ctx context.Context, userID uuid.UUID) (biometric.Biometric, error)
		History(ctx context.Context, userID uuid.UUID, limit int) ([]biometric.Biometric, error)
	}
	Health interface {
		Between(ctx context.Context, userID uuid.UUID, metric string, since, until time.Time) ([]health.Stored, error)
		Latest(ctx context.Context, userID uuid.UUID, metric string, since, until time.Time) (health.Stored, bool, error)
	}
	Activity interface {
		ListBetween(ctx context.Context, userID uuid.UUID, rg timerange.Range) ([]activity.Session, error)
	}
	Streaks interface {
		Streak(ctx context.Context, user users.User) (int, error)
	}
	Timeline interface {
		Timeline(ctx context.Context, user users.User, rg timerange.Range, limit int) ([]dashboard.Entry, error)
	}
	Caffeine interface {
		Between(ctx context.Context, user users.User, rg timerange.Range) ([]caffeine.Entry, error)
	}
	Fasting interface {
		Overlapping(ctx context.Context, user users.User, rg timerange.Range) ([]fasting.Session, error)
	}
	Supplements interface {
		Between(ctx context.Context, user users.User, rg timerange.Range) ([]supplements.Entry, error)
	}
	ScreenTime interface {
		ForDate(ctx context.Context, user users.User, date time.Time) (screentime.Day, bool, error)
	}
	Soreness interface {
		OnDate(ctx context.Context, user users.User, date time.Time) ([]soreness.Entry, error)
	}
	Milestones interface {
		List(ctx context.Context, user users.User) ([]milestones.Tracker, error)
	}
	Preferences interface {
		Get(ctx context.Context, userID uuid.UUID) (preferences.Preferences, error)
	}
	CheckInTotals interface {
		Total(ctx context.Context, userID uuid.UUID) (int, error)
	}
	// CheckIns is today's check-in and the fingerprint the live streak tile
	// polls. checkins.Service satisfies it.
	CheckIns interface {
		Today(ctx context.Context, user users.User) (checkin.CheckIn, error)
		Version(ctx context.Context, userID uuid.UUID) (string, error)
	}
)

// The trackers' timeline kinds live with the rest of the feed's, in the
// dashboard, so My Day, insights and Records all read the same rows.
const (
	KindCaffeine   = dashboard.KindCaffeine
	KindSupplement = dashboard.KindSupplement
	KindFasting    = dashboard.KindFasting
)

// Vitamins Apple Health may report from food apps, mapped to the tracked
// nutrient each covers.
var vitaminMetrics = map[string]string{
	"dietary_vitamin_a": "vitamin_a",
	"dietary_vitamin_c": "vitamin_c",
	"dietary_vitamin_d": "vitamin_d",
}

// Options keeps the constructor readable. Every field but Rules is optional:
// a nil slice is an empty card, never a failed page.
type Options struct {
	Rules      Repository
	Hydration  Hydration
	Sleep      Sleep
	Food       Food
	MacroGoals MacroGoals
	Biometrics Biometrics
	Health     Health
	Activity   Activity
	Streaks    Streaks
	Timeline   Timeline

	Caffeine      Caffeine
	Fasting       Fasting
	Supplements   Supplements
	ScreenTime    ScreenTime
	Soreness      Soreness
	Milestones    Milestones
	Preferences   Preferences
	CheckInTotals CheckInTotals
	CheckIns      CheckIns

	// What the live snapshot reads besides; see LoadLive.
	CheckInLog CheckInLog
	Training   Training
	Recovery   Recovery
	Habits     Habits
	Goals      Goals

	// Now is the clock. Nil means time.Now; tests pin it.
	Now func() time.Time
}

type Service struct {
	rules      Repository
	hydration  Hydration
	sleep      Sleep
	food       Food
	macroGoals MacroGoals
	biometrics Biometrics
	health     Health
	activity   Activity
	streaks    Streaks
	timeline   Timeline
	now        func() time.Time

	caffeine      Caffeine
	fasting       Fasting
	supplements   Supplements
	screenTime    ScreenTime
	soreness      Soreness
	milestones    Milestones
	preferences   Preferences
	checkInTotals CheckInTotals
	checkIns      CheckIns

	checkInLog CheckInLog
	training   Training
	recovery   Recovery
	habits     Habits
	goals      Goals
	briefings  dashboard.Briefings
}

// Repository is the persistence Service needs. Service names it rather than
// the Postgres type so the database stays a detail of the composition root:
// NewRepository is what the process wires, and a test can hand Service
// anything that keeps day rules.
type Repository interface {
	ListRules(ctx context.Context, userID uuid.UUID) ([]day.Rule, error)
	UpsertRule(ctx context.Context, userID uuid.UUID, rule day.Rule) (day.Rule, error)
	DeleteRule(ctx context.Context, userID uuid.UUID, kind day.RuleKind) error
}

func NewService(opts Options) *Service {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		rules:      opts.Rules,
		hydration:  opts.Hydration,
		sleep:      opts.Sleep,
		food:       opts.Food,
		macroGoals: opts.MacroGoals,
		biometrics: opts.Biometrics,
		health:     opts.Health,
		activity:   opts.Activity,
		streaks:    opts.Streaks,
		timeline:   opts.Timeline,
		now:        now,

		caffeine:      opts.Caffeine,
		fasting:       opts.Fasting,
		supplements:   opts.Supplements,
		screenTime:    opts.ScreenTime,
		soreness:      opts.Soreness,
		milestones:    opts.Milestones,
		preferences:   opts.Preferences,
		checkInTotals: opts.CheckInTotals,
		checkIns:      opts.CheckIns,

		checkInLog: opts.CheckInLog,
		training:   opts.Training,
		recovery:   opts.Recovery,
		habits:     opts.Habits,
		goals:      opts.Goals,
	}
}

// Snapshot is one local date, everything on it.
type Snapshot struct {
	Date    time.Time // midnight, in the reader's zone
	Now     time.Time // in the reader's zone
	IsToday bool

	Food     day.Food
	Water    day.Water
	Activity day.ActivityRings
	Sleep    *day.Sleep
	Workouts day.Workouts
	Body     day.Body
	Streak   int
	Level    int
	// TodayCheckIn is today's entry, nil until there is one. It is about the
	// reader's today whichever date is on screen, like the streak.
	TodayCheckIn *checkin.CheckIn
	// CheckInVersion is what the live streak tile sends back when it polls.
	CheckInVersion string

	Caffeine   day.Caffeine
	Fast       *day.Fast
	Nutrients  day.Nutrients
	Milestones []day.Milestone

	// Vitals. Nil means not measured, which the tile shows as a dash.
	EnergyPercent   *int
	DaylightMinutes *int
	ScreenMinutes   *int

	Timeline []dashboard.Entry
	Rules    []day.Rule
	Markers  []day.Marker

	// Around is the timeline from the evening before to the small hours
	// after, for the rail: a meal at 01:00 belongs to the night it ended,
	// and the page shows it faded beside the date rather than losing it.
	Around []dashboard.Entry
	// Fasts are every fast touching that wider window, for the rail's bands.
	Fasts []day.Fast
}

// Rail window around a date: from the evening before to the small hours
// after.
const (
	RailBefore = 6 * time.Hour
	RailAfter  = 29 * time.Hour
)

// ParseDate reads a ?date= value in the reader's zone. Empty or malformed is
// today: a hand-edited URL must not take the page down.
func ParseDate(q string, loc *time.Location, now time.Time) time.Time {
	if t, err := time.Parse(time.DateOnly, q); err == nil {
		return timerange.StartOfDay(time.Date(t.Year(), t.Month(), t.Day(), 12, 0, 0, 0, loc))
	}
	return timerange.StartOfDay(now.In(loc))
}

// Load gathers one date.
//
// Slices are queried concurrently, with the dashboard's error policy: a
// missing row is an empty card, a real error fails the page.
func (s *Service) Load(ctx context.Context, user users.User, date time.Time) (Snapshot, error) {
	loc := user.Location()
	now := s.now().In(loc)
	date = timerange.StartOfDay(date.In(loc))
	rg := timerange.Between(date, timerange.AddDays(date, 1))

	snap := Snapshot{
		Date:    date,
		Now:     now,
		IsToday: rg.Contains(now),
	}

	g, gctx := lifecycle.WithContext(ctx)

	g.Go(func() error { return s.loadFood(gctx, user, date, &snap) })
	g.Go(func() error { return s.loadWater(gctx, user, rg, &snap) })
	g.Go(func() error { return s.loadSleep(gctx, user, rg, &snap) })
	g.Go(func() error { return s.loadMovement(gctx, user, rg, &snap) })
	g.Go(func() error { return s.loadBody(gctx, user, &snap) })
	g.Go(func() error { return s.loadEnergy(gctx, user, rg, &snap) })

	if s.streaks != nil {
		g.Go(func() (err error) { snap.Streak, err = s.streaks.Streak(gctx, user); return })
	}
	if s.health != nil {
		g.Go(func() error {
			mins, ok, err := s.sum(gctx, user.ID, metricDaylight, rg.Since, rg.Until)
			if ok {
				snap.DaylightMinutes = util.Ptr(int(mins))
			}
			return err
		})
	}
	if s.timeline != nil {
		g.Go(func() (err error) {
			// No cap: the day view is the whole day, and one day is small.
			snap.Timeline, err = s.timeline.Timeline(gctx, user, rg, 0)
			return
		})
	}

	var caffeineEntries []caffeine.Entry
	if s.caffeine != nil {
		g.Go(func() error {
			entries, err := s.caffeine.Between(gctx, user, rg)
			if err != nil {
				return err
			}
			caffeineEntries = entries
			return nil
		})
	}
	if s.supplements != nil {
		g.Go(func() error {
			entries, err := s.supplements.Between(gctx, user, rg)
			if err != nil {
				return err
			}
			var also []string
			if s.health != nil {
				for metric, nutrient := range vitaminMetrics {
					if _, ok, err := s.sum(gctx, user.ID, metric, rg.Since, rg.Until); err != nil {
						return err
					} else if ok {
						also = append(also, nutrient)
					}
				}
			}
			cov := supplement.CoverageFor(entries, also)
			snap.Nutrients = day.Nutrients{Covered: cov.Covered, Missing: cov.Missing}
			return nil
		})
	} else {
		snap.Nutrients = day.Nutrients{Missing: supplement.Nutrients()}
	}
	around := timerange.Between(date.Add(-RailBefore), date.Add(RailAfter))
	if s.timeline != nil {
		g.Go(func() (err error) {
			snap.Around, err = s.timeline.Timeline(gctx, user, around, 0)
			return
		})
	}
	if s.fasting != nil {
		g.Go(func() error {
			fasts, err := s.fasting.Overlapping(gctx, user, around)
			if err != nil {
				return err
			}
			for _, f := range fasts {
				elapsed := f.Elapsed(now)
				snap.Fasts = append(snap.Fasts, day.Fast{
					StartedAt: f.StartedAt.In(loc), EndedAt: f.EndedAt, TargetHours: f.TargetHours,
					Elapsed: elapsed, Phase: string(fast.PhaseAt(elapsed)), Fraction: f.Fraction(now),
				})
			}
			return nil
		})
		g.Go(func() error {
			fasts, err := s.fasting.Overlapping(gctx, user, rg)
			if err != nil || len(fasts) == 0 {
				return err
			}
			f := fasts[0]
			elapsed := f.Elapsed(now)
			snap.Fast = &day.Fast{
				StartedAt: f.StartedAt.In(loc), EndedAt: f.EndedAt, TargetHours: f.TargetHours,
				Elapsed: elapsed, Phase: string(fast.PhaseAt(elapsed)), Fraction: f.Fraction(now),
			}
			return nil
		})
	}
	if s.screenTime != nil {
		g.Go(func() error {
			d, ok, err := s.screenTime.ForDate(gctx, user, date)
			if err != nil {
				return err
			}
			if ok {
				snap.ScreenMinutes = &d.Minutes
				return nil
			}
			mins, ok, err := s.sum(gctx, user.ID, metricScreenMinutes, rg.Since, rg.Until)
			if ok {
				snap.ScreenMinutes = util.Ptr(int(mins))
			}
			return err
		})
	}
	if s.milestones != nil {
		g.Go(func() error {
			list, err := s.milestones.List(gctx, user)
			for _, t := range list {
				snap.Milestones = append(snap.Milestones, day.Milestone{
					ID: t.ID.String(), Name: t.Name, MonthsSince: t.MonthsSince(date), Fraction: t.Fraction(date), Due: t.Due(date),
				})
			}
			return err
		})
	}
	if s.checkInTotals != nil {
		g.Go(func() error {
			total, err := s.checkInTotals.Total(gctx, user.ID)
			snap.Level = day.LevelFor(total)
			return err
		})
	}
	if s.checkIns != nil {
		g.Go(func() (err error) {
			snap.TodayCheckIn, snap.CheckInVersion, err = s.todayCheckIn(gctx, user)
			return err
		})
	}
	g.Go(func() error {
		rules, err := s.Rules(gctx, user.ID)
		if err != nil {
			return err
		}
		snap.Rules = rules
		snap.Markers = markersFor(rules, date, now)
		return nil
	})

	if err := g.Wait(); err != nil {
		return Snapshot{}, err
	}

	snap.Caffeine = caffeineFor(caffeineEntries, snap.Rules, date, now)
	return snap, nil
}

// caffeineFor sums the day's caffeine and checks it against the cutoff rule.
// Active is measured at now for today and at the end of the day for the past.
func caffeineFor(entries []caffeine.Entry, rules []day.Rule, date, now time.Time) day.Caffeine {
	at := now
	if end := timerange.AddDays(date, 1); at.After(end) {
		at = end
	}
	out := day.Caffeine{
		TotalMG:  caffeinecalc.Total(entries),
		ActiveMG: int(caffeinecalc.Active(entries, at)),
		LimitMG:  caffeinecalc.DailyLimitMG,
	}
	for _, r := range rules {
		if r.Kind != day.RuleCaffeineCutoff || !r.Enabled {
			continue
		}
		cutoff := r.On(date)
		for _, e := range entries {
			if !e.LoggedAt.Before(cutoff) {
				out.AfterCutoff = true
			}
		}
	}
	return out
}

// Rules lists a person's day rules.
func (s *Service) Rules(ctx context.Context, userID uuid.UUID) ([]day.Rule, error) {
	if s.rules == nil {
		return nil, nil
	}
	return s.rules.ListRules(ctx, userID)
}

// SetRule creates or replaces one rule.
func (s *Service) SetRule(ctx context.Context, userID uuid.UUID, rule day.Rule) (day.Rule, error) {
	if err := rule.Validate(); err != nil {
		return day.Rule{}, err
	}
	return s.rules.UpsertRule(ctx, userID, rule)
}

// DeleteRule removes one rule. Removing a rule that is not there is not an
// error: the end state is the one asked for.
func (s *Service) DeleteRule(ctx context.Context, userID uuid.UUID, kind day.RuleKind) error {
	if !kind.Valid() {
		return apperr.Wrap(apperr.ErrValidation, "unknown rule kind %q", kind)
	}
	return s.rules.DeleteRule(ctx, userID, kind)
}

func markersFor(rules []day.Rule, date, now time.Time) []day.Marker {
	out := make([]day.Marker, 0, len(rules))
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		at := r.On(date)
		out = append(out, day.Marker{Kind: r.Kind, At: at, Passed: !at.After(now)})
	}
	return out
}

func (s *Service) loadFood(ctx context.Context, user users.User, date time.Time, snap *Snapshot) error {
	if s.food != nil {
		entries, err := s.food.Day(ctx, user.ID, date)
		if err != nil {
			return err
		}
		for _, e := range entries {
			snap.Food.Calories += e.Macros.Calories
			snap.Food.ProteinG += e.Macros.ProteinG
			snap.Food.CarbG += e.Macros.CarbG
			snap.Food.FatG += e.Macros.FatG
			snap.Food.Entries++
		}
	}

	synced, err := s.SyncedFood(ctx, user.ID, date)
	if err != nil {
		return err
	}
	snap.Food.Calories += synced.Calories
	snap.Food.ProteinG += synced.ProteinG
	snap.Food.CarbG += synced.CarbG
	snap.Food.FatG += synced.FatG

	if s.macroGoals == nil {
		return nil
	}
	plan, err := s.macroGoals.Current(ctx, user.ID)
	switch {
	case err == nil:
		snap.Food.HasGoal = true
		snap.Food.CalorieGoal = plan.CalorieGoal
		snap.Food.ProteinGoalG = plan.ProteinG
		snap.Food.CarbGoalG = plan.CarbG
		snap.Food.FatGoalG = plan.FatG
		return nil
	case apperr.Is(err, apperr.ErrNotFound):
		return nil
	default:
		return err
	}
}

// SyncedFood is food logged in another app on date's day and synced through
// Apple Health. The phone never uploads what this app wrote itself, so it adds
// to the food log without counting anything twice.
func (s *Service) SyncedFood(ctx context.Context, userID uuid.UUID, date time.Time) (meals.Macros, error) {
	var out meals.Macros
	if s.health == nil {
		return out, nil
	}
	start := timerange.StartOfDay(date)
	next := timerange.AddDays(start, 1)
	for metric, into := range map[string]*float64{
		metricDietaryEnergy:  &out.Calories,
		metricDietaryProtein: &out.ProteinG,
		metricDietaryCarbs:   &out.CarbG,
		metricDietaryFat:     &out.FatG,
	} {
		v, _, err := s.sum(ctx, userID, metric, start, next)
		if err != nil {
			return meals.Macros{}, err
		}
		*into = v
	}
	return out, nil
}

func (s *Service) loadWater(ctx context.Context, user users.User, rg timerange.Range, snap *Snapshot) error {
	snap.Water.TargetML = hydration.DefaultDailyTargetML
	if s.hydration != nil {
		days, err := s.hydration.DaysBetween(ctx, user, rg)
		if err != nil {
			return err
		}
		for _, d := range days {
			snap.Water.TotalML += d.TotalML
			if d.TargetML > 0 {
				snap.Water.TargetML = d.TargetML
			}
		}
	}
	if s.health != nil {
		ml, _, err := s.sum(ctx, user.ID, metricDietaryWater, rg.Since, rg.Until)
		if err != nil {
			return err
		}
		snap.Water.TotalML += int(ml)
	}
	return nil
}

// loadSleep prefers the device's staged night and falls back to the manual
// log. A manual rating still rides along: a watch knows how long, only the
// person knows how well.
func (s *Service) loadSleep(ctx context.Context, user users.User, rg timerange.Range, snap *Snapshot) error {
	var manual *sleep.Log
	if s.sleep != nil {
		logs, err := s.sleep.ListBetween(ctx, user, rg)
		if err != nil {
			return err
		}
		if len(logs) > 0 {
			manual = &logs[0]
		}
	}

	var blocks []day.SleepBlock
	source := ""
	if s.health != nil {
		since, until := day.NightWindow(rg.Since)
		for stage, metric := range day.StageMetrics() {
			rows, err := s.health.Between(ctx, user.ID, metric, since, until)
			if err != nil {
				return err
			}
			for _, r := range rows {
				end := r.StartedAt.Add(time.Duration(r.Value * float64(time.Minute)))
				if r.EndedAt != nil {
					end = *r.EndedAt
				}
				blocks = append(blocks, day.SleepBlock{Stage: stage, Start: r.StartedAt.In(rg.Location()), End: end.In(rg.Location())})
				source = r.Source
			}
		}
	}

	if night, ok := day.SleepFromBlocks(blocks, source); ok {
		if manual != nil {
			night.Quality = manual.Quality
		}
		snap.Sleep = &night
		return nil
	}
	if manual != nil {
		night := day.Sleep{TotalMinutes: manual.DurationMinutes, Quality: manual.Quality, Source: "manual"}
		if manual.Bedtime != "" && manual.WakeTime != "" {
			wake := day.Rule{At: manual.WakeTime}.On(rg.Since)
			bed := day.Rule{At: manual.Bedtime}.On(rg.Since)
			if bed.After(wake) {
				bed = bed.AddDate(0, 0, -1)
			}
			night.Start, night.End = &bed, &wake
		}
		snap.Sleep = &night
	}
	return nil
}

// loadMovement fills the rings and the workout card.
//
// The rings prefer the device's own totals — a watch sees movement no workout
// captures. Without a device, finished sessions stand in, so someone who only
// logs in-app still sees their rings move.
func (s *Service) loadMovement(ctx context.Context, user users.User, rg timerange.Range, snap *Snapshot) error {
	snap.Activity = day.ActivityRings{
		Move:     day.Ring{Goal: day.DefaultMoveGoalKcal},
		Exercise: day.Ring{Goal: day.DefaultExerciseGoalMins},
		Stand:    day.Ring{Goal: day.DefaultStandGoalHours},
	}

	if err := s.loadWorkouts(ctx, user, rg, snap); err != nil {
		return err
	}
	snap.Activity.Move.Value = snap.Workouts.Calories
	snap.Activity.Exercise.Value = float64(snap.Workouts.Minutes)

	if s.health == nil {
		return nil
	}
	if kcal, ok, err := s.sum(ctx, user.ID, metricActiveCalories, rg.Since, rg.Until); err != nil {
		return err
	} else if ok {
		snap.Activity.Move.Value = kcal
	}
	if mins, ok, err := s.sum(ctx, user.ID, metricExerciseMinutes, rg.Since, rg.Until); err != nil {
		return err
	} else if ok {
		snap.Activity.Exercise.Value = mins
	}
	hours, _, err := s.sum(ctx, user.ID, metricStandHours, rg.Since, rg.Until)
	snap.Activity.Stand.Value = hours
	return err
}

// loadWorkouts sums the finished sessions that started in rg: one that ran
// past midnight belongs to the day it began, as it does in the training week.
func (s *Service) loadWorkouts(ctx context.Context, user users.User, rg timerange.Range, snap *Snapshot) error {
	if s.activity == nil {
		return nil
	}
	// The list goes by when a session ended, so it reaches a day further.
	ended := timerange.Between(rg.Since, timerange.AddDays(rg.Until, 1))
	sessions, err := s.activity.ListBetween(ctx, user.ID, ended)
	if err != nil {
		return err
	}
	for _, sess := range sessions {
		if sess.EndedAt == nil || !rg.Contains(sess.StartedAt) {
			continue
		}
		snap.Workouts.Count++
		mins := int(sess.EndedAt.Sub(sess.StartedAt).Minutes()) - sess.TotalPausedSeconds/60
		if mins > 0 {
			snap.Workouts.Minutes += mins
		}
		if sess.CaloriesBurned != nil {
			snap.Workouts.Calories += *sess.CaloriesBurned
		}
		name := sess.ActivityCode
		if met, ok := activity.LookupMET(sess.ActivityCode); ok {
			name = met.Name
		}
		snap.Workouts.Labels = append(snap.Workouts.Labels, name)
		snap.Workouts.LastAt = later(snap.Workouts.LastAt, later(*sess.EndedAt, sess.CreatedAt))
	}
	return nil
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// loadBody takes the newer of the last manual measurement and the last weight
// a device reported. Height only ever comes from the manual record.
func (s *Service) loadBody(ctx context.Context, user users.User, snap *Snapshot) error {
	var (
		weight   *float64
		weighed  time.Time
		heightCm *float64
	)
	if s.biometrics != nil {
		b, err := s.biometrics.Current(ctx, user.ID)
		switch {
		case err == nil:
			w, h := b.WeightKg, b.HeightCm
			weight, weighed = &w, b.CreatedAt
			if h > 0 {
				heightCm = &h
			}
		case !apperr.Is(err, apperr.ErrNotFound):
			return err
		}
	}
	if s.health != nil {
		latest, ok, err := s.latestReading(ctx, user.ID, metricBodyMass)
		if err != nil {
			return err
		}
		if ok && latest.StartedAt.After(weighed) {
			weight = util.Ptr(latest.Value)
		}
	}

	snap.Body.WeightKg = weight
	snap.Body.HeightCm = heightCm

	if s.preferences != nil {
		p, err := s.preferences.Get(ctx, user.ID)
		if err != nil {
			return err
		}
		snap.Body.TargetWeightKg = p.TargetWeightKg
	}
	if s.soreness != nil {
		entries, err := s.soreness.OnDate(ctx, user, snap.Date)
		if err != nil {
			return err
		}
		for _, e := range entries {
			snap.Body.Soreness = append(snap.Body.Soreness, day.Soreness{Region: e.Region, Severity: e.Severity})
		}
	}
	if s.health != nil {
		sys, hasSys, err := s.latestReading(ctx, user.ID, metricSystolic)
		if err != nil {
			return err
		}
		dia, hasDia, err := s.latestReading(ctx, user.ID, metricDiastolic)
		if err != nil {
			return err
		}
		if hasSys && hasDia {
			snap.Body.BloodPressure = &day.BloodPressure{
				Systolic: int(math.Round(sys.Value)), Diastolic: int(math.Round(dia.Value)), At: sys.StartedAt,
			}
		}
	}
	if weight != nil && heightCm != nil {
		m := *heightCm / 100
		snap.Body.BMI = util.Ptr(*weight / (m * m))
	}
	return nil
}

// latestReading is the newest reading of a metric the body card may show: from
// the last 90 days, and not dated ahead of now beyond a minute of clock skew.
func (s *Service) latestReading(ctx context.Context, userID uuid.UUID, metric string) (health.Stored, bool, error) {
	now := s.now()
	return s.health.Latest(ctx, userID, metric, now.AddDate(0, 0, -90), now.Add(time.Minute))
}

// loadEnergy estimates today's charge. Only for today: "how charged were you
// at some point last Tuesday" has no honest answer.
func (s *Service) loadEnergy(ctx context.Context, user users.User, rg timerange.Range, snap *Snapshot) error {
	if !snap.IsToday || s.health == nil {
		return nil
	}

	in := day.EnergyInputs{Now: snap.Now}

	// Sleep and activity are computed by sibling loaders concurrently, so this
	// reads what it needs directly rather than racing them for the snapshot.
	var sleepSnap Snapshot
	if err := s.loadSleep(ctx, user, rg, &sleepSnap); err != nil {
		return err
	}
	if sleepSnap.Sleep != nil {
		in.SleepMinutes = util.Ptr(sleepSnap.Sleep.TotalMinutes)
		in.WokeAt = sleepSnap.Sleep.End
	}
	kcal, _, err := s.sum(ctx, user.ID, metricActiveCalories, rg.Since, rg.Until)
	if err != nil {
		return err
	}
	in.ActiveKcal = kcal

	baselineSince := rg.Since.AddDate(0, 0, -baselineDays)
	_, hrv, err := health.HRV(ctx, s.health, user.ID, baselineSince, rg.Until)
	if err != nil {
		return err
	}
	in.HRV, in.HRVBaseline = todayAndBaseline(hrv, rg)
	restingHR, err := s.health.Between(ctx, user.ID, metricRestingHR, baselineSince, rg.Until)
	if err != nil {
		return err
	}
	in.RestingHR, in.RestingHRBaseline = todayAndBaseline(restingHR, rg)

	if pct, ok := day.Energy(in); ok {
		snap.EnergyPercent = &pct
	}
	return nil
}

// todayAndBaseline is the mean of a metric's readings today, and of those before.
func todayAndBaseline(rows []health.Stored, rg timerange.Range) (*float64, *float64) {
	var today, base []float64
	for _, r := range rows {
		if rg.Contains(r.StartedAt) {
			today = append(today, r.Value)
		} else {
			base = append(base, r.Value)
		}
	}
	return mean(today), mean(base)
}

// sum totals one metric over a window, reporting whether anything was there.
func (s *Service) sum(ctx context.Context, userID uuid.UUID, metric string, since, until time.Time) (float64, bool, error) {
	if s.health == nil {
		return 0, false, nil
	}
	rows, err := s.health.Between(ctx, userID, metric, since, until)
	if err != nil {
		return 0, false, err
	}
	total := 0.0
	for _, r := range rows {
		total += r.Value
	}
	return total, len(rows) > 0, nil
}

func mean(vs []float64) *float64 {
	if len(vs) == 0 {
		return nil
	}
	total := 0.0
	for _, v := range vs {
		total += v
	}
	return util.Ptr(total / float64(len(vs)))
}

// StreakTile is what the live streak tile draws.
type StreakTile struct {
	Streak       int
	TodayCheckIn *checkin.CheckIn
	Version      string
}

// CheckInVersion fingerprints the reader's check-ins; empty when check-ins
// are not wired, which the tile treats as never changing.
func (s *Service) CheckInVersion(ctx context.Context, userID uuid.UUID) (string, error) {
	if s.checkIns == nil {
		return "", nil
	}
	return s.checkIns.Version(ctx, userID)
}

// LoadStreakTile is the streak and today's check-in alone, for the tile's
// refresh: three small queries rather than the whole day.
func (s *Service) LoadStreakTile(ctx context.Context, user users.User) (StreakTile, error) {
	var tile StreakTile
	g, gctx := lifecycle.WithContext(ctx)
	if s.streaks != nil {
		g.Go(func() (err error) { tile.Streak, err = s.streaks.Streak(gctx, user); return })
	}
	if s.checkIns != nil {
		g.Go(func() (err error) {
			tile.TodayCheckIn, tile.Version, err = s.todayCheckIn(gctx, user)
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return StreakTile{}, err
	}
	return tile, nil
}

// todayCheckIn is today's entry, nil when there is none yet, and the version.
// The version is read first, so a save landing in between shows up on the
// next poll instead of hiding behind a version that already includes it.
func (s *Service) todayCheckIn(ctx context.Context, user users.User) (*checkin.CheckIn, string, error) {
	version, err := s.checkIns.Version(ctx, user.ID)
	if err != nil {
		return nil, "", err
	}
	c, err := s.checkIns.Today(ctx, user)
	switch {
	case err == nil:
		return &c, version, nil
	case apperr.Is(err, apperr.ErrNotFound):
		return nil, version, nil
	default:
		return nil, "", err
	}
}
