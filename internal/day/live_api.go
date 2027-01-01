package day

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	"github.com/NorthAIProject/north-client/internal/auth"
	"github.com/NorthAIProject/north-client/internal/day/day"
	"github.com/NorthAIProject/north-client/internal/hydration"
	"github.com/NorthAIProject/north-client/internal/shared/httpx"
	"github.com/NorthAIProject/north-client/internal/workouts"
)

// SnapshotResponse is one date as it stands now, for the top of Today. States
// are open strings: treat one you do not know as planned.
type SnapshotResponse struct {
	// Date is YYYY-MM-DD in the person's zone.
	Date    string    `json:"date"`
	IsToday bool      `json:"isToday"`
	Now     time.Time `json:"now"`

	// Summary is today in at most two sentences, in the reader's language,
	// built only from the fields below. Empty for any other date.
	Summary string `json:"summary"`
	// CoachPrompts are up to four things to ask the coach, in the person's
	// voice. Empty for any other date.
	CoachPrompts []string `json:"coachPrompts"`

	Workout SnapshotWorkout `json:"workout"`
	// Finished are the day's finished workouts, planned or not.
	Finished WorkoutsView `json:"finished"`
	// Recovery is absent for another date, or without enough readings.
	Recovery    *SnapshotRecovery   `json:"recovery,omitempty"`
	Nutrition   SnapshotNutrition   `json:"nutrition"`
	Water       SnapshotWater       `json:"water"`
	Sleep       *SnapshotSleep      `json:"sleep,omitempty"`
	CheckIn     *TodayCheckInView   `json:"checkIn,omitempty"`
	Habits      []SnapshotHabit     `json:"habits"`
	Goal        *SnapshotGoal       `json:"goal,omitempty"`
	Consistency SnapshotConsistency `json:"consistency"`
	// Briefing is today's written one, which is opt-in: most days have none.
	Briefing *SnapshotBriefing `json:"briefing,omitempty"`
}

type SnapshotWorkout struct {
	// Status is planned, active, completed, missed, skipped, moved, rest or
	// none, and may grow. rest and none carry no session.
	Status string `json:"status"`
	// Label is the session's name as shown. PlanID, DayIndex and Weekday
	// locate it as in GET /training/week.
	Label         string     `json:"label,omitempty"`
	Weekday       string     `json:"weekday,omitempty"`
	PlanID        *uuid.UUID `json:"planId,omitempty"`
	DayIndex      *int       `json:"dayIndex,omitempty"`
	StartTime     string     `json:"startTime,omitempty"`
	ExerciseCount int        `json:"exerciseCount"`
	// Minutes is how long the session was asked to be; absent when unknown.
	Minutes int `json:"minutes,omitempty"`
	// Lighter is today's session taken at about 60% of its sets.
	Lighter bool `json:"lighter"`
	// MovedFrom and MovedTo are English weekday names.
	MovedFrom string `json:"movedFrom,omitempty"`
	MovedTo   string `json:"movedTo,omitempty"`
	// Receipt is what a completed session came to, when it was timed.
	Receipt *workouts.SessionReceipt `json:"receipt,omitempty"`
}

type SnapshotRecovery struct {
	// Points is 0-100.
	Points  int    `json:"points"`
	Verdict string `json:"verdict"`
	// Label compares today with the person's usual, in their language.
	Label string `json:"label"`
	// Low is a day to go easier on.
	Low bool `json:"low"`
}

type SnapshotNutrition struct {
	// Logged is whether anything eaten is known, from this app or another.
	Logged bool `json:"logged"`
	// Entries is how many were logged in this app.
	Entries  int        `json:"entries"`
	Calories float64    `json:"calories"`
	ProteinG float64    `json:"proteinG"`
	CarbG    float64    `json:"carbG"`
	FatG     float64    `json:"fatG"`
	Goal     *MacroGoal `json:"goal,omitempty"`
}

type SnapshotWater struct {
	TotalML  int `json:"totalMl"`
	TargetML int `json:"targetMl"`
	// IncrementML is what one tap adds.
	IncrementML int `json:"incrementMl"`
}

type SnapshotSleep struct {
	TotalMinutes int    `json:"totalMinutes"`
	Quality      *int   `json:"quality,omitempty"`
	Source       string `json:"source"`
}

type SnapshotHabit struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Done bool      `json:"done"`
}

// SnapshotGoal is the goal ranked first, as of now.
type SnapshotGoal struct {
	ID    uuid.UUID `json:"id"`
	Title string    `json:"title"`
	// Progress is 0-100; absent when the goal has nothing to measure it by.
	Progress *int `json:"progress,omitempty"`
	// TargetDate is YYYY-MM-DD; absent when the goal is open-ended.
	TargetDate string `json:"targetDate,omitempty"`
}

type SnapshotConsistency struct {
	// CheckInStreak is as of now, whichever date is read.
	CheckInStreak int `json:"checkInStreak"`
	// SessionsDone of SessionsPlanned is the training week around the date.
	SessionsDone    int `json:"sessionsDone"`
	SessionsPlanned int `json:"sessionsPlanned"`
}

type SnapshotBriefing struct {
	// ReportID opens it: GET /reports/{id}.
	ReportID    uuid.UUID  `json:"reportId"`
	GeneratedAt *time.Time `json:"generatedAt,omitempty"`
	// Stale is true once a meal, workout or check-in was logged after it.
	Stale bool `json:"stale"`
}

func (a *API) snapshot(c *echo.Context) error {
	ctx := c.Request().Context()
	user := auth.MustUser(ctx)
	now := a.svc.now()
	live, err := a.svc.LoadLive(ctx, user, ParseDate(c.QueryParam("date"), user.Location(), now), now)
	if err != nil {
		return httpx.Fail(err, "The day could not be loaded.")
	}
	return c.JSON(http.StatusOK, ProjectLive(ctx, live))
}

// ProjectLive is the snapshot payload, worded in ctx's language.
func ProjectLive(ctx context.Context, l Live) SnapshotResponse {
	out := SnapshotResponse{
		Date: l.Date.Format(time.DateOnly), IsToday: l.IsToday, Now: l.Now,
		Summary: l.Summary(ctx), CoachPrompts: l.CoachPrompts(ctx),
		Workout: workoutView(l.Workout),
		Finished: WorkoutsView{
			Count: l.Finished.Count, Minutes: l.Finished.Minutes, Calories: l.Finished.Calories,
			Labels: append([]string{}, l.Finished.Labels...),
		},
		Nutrition: SnapshotNutrition{
			Logged: l.Food.Logged(), Entries: l.Food.Entries,
			Calories: l.Food.Calories, ProteinG: l.Food.ProteinG, CarbG: l.Food.CarbG, FatG: l.Food.FatG,
			Goal: macroGoalView(l.Food),
		},
		Water:  SnapshotWater{TotalML: l.Water.TotalML, TargetML: l.Water.TargetML, IncrementML: hydration.Glass},
		Habits: make([]SnapshotHabit, 0, len(l.Habits)),
		Consistency: SnapshotConsistency{
			CheckInStreak: l.Streak, SessionsDone: l.SessionsDone, SessionsPlanned: l.SessionsPlanned,
		},
	}
	if score := l.Recovery.Score; score.HasData {
		out.Recovery = &SnapshotRecovery{
			Points: score.Points, Verdict: string(score.Verdict()), Label: l.Recovery.WordIn(ctx), Low: l.Recovery.Low(),
		}
	}
	if s := l.Sleep; s != nil {
		out.Sleep = &SnapshotSleep{TotalMinutes: s.TotalMinutes, Quality: s.Quality, Source: s.Source}
	}
	if c := l.CheckIn; c != nil {
		out.CheckIn = &TodayCheckInView{Mood: c.Mood, Energy: c.Energy, UpdatedAt: c.UpdatedAt}
	}
	for _, h := range l.Habits {
		out.Habits = append(out.Habits, SnapshotHabit(h))
	}
	if g := l.Goal; g != nil {
		out.Goal = &SnapshotGoal{ID: g.ID, Title: g.Title}
		if pct, ok := g.Progress(); ok {
			out.Goal.Progress = &pct
		}
		if !g.TargetDate.IsZero() {
			out.Goal.TargetDate = g.TargetDate.Format(time.DateOnly)
		}
	}
	if b := l.Briefing; b != nil {
		out.Briefing = &SnapshotBriefing{ReportID: b.ID, GeneratedAt: b.GeneratedAt, Stale: l.BriefingStale()}
	}
	return out
}

func workoutView(w Workout) SnapshotWorkout {
	out := SnapshotWorkout{Status: w.State, Minutes: w.Minutes, Lighter: w.Lighter, MovedFrom: w.MovedFrom}
	s := w.Session
	if s == nil {
		return out
	}
	out.Label, out.Weekday, out.StartTime, out.MovedTo = s.Label, s.Weekday, s.Day.StartTime, s.MovedTo
	out.PlanID, out.DayIndex, out.ExerciseCount = &s.PlanID, &s.DayIndex, len(s.Day.Exercises)
	if r := s.Receipt; r != nil {
		receipt := workouts.SessionReceipt(*r)
		out.Receipt = &receipt
	}
	return out
}

func macroGoalView(f day.Food) *MacroGoal {
	if !f.HasGoal {
		return nil
	}
	return &MacroGoal{Calories: f.CalorieGoal, ProteinG: f.ProteinGoalG, CarbG: f.CarbGoalG, FatG: f.FatGoalG}
}
