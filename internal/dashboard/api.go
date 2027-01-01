package dashboard

import (
	"context"
	"net/http"
	"time"

	"github.com/FACorreiaa/go-utils/pkg/util"
	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	"github.com/NorthAIProject/north-client/internal/auth"
	"github.com/NorthAIProject/north-client/internal/checkins"
	"github.com/NorthAIProject/north-client/internal/checkins/checkin"
	"github.com/NorthAIProject/north-client/internal/conversations"
	"github.com/NorthAIProject/north-client/internal/goals/goal"
	"github.com/NorthAIProject/north-client/internal/nudges/nudge"
	"github.com/NorthAIProject/north-client/internal/reports/report"
	"github.com/NorthAIProject/north-client/internal/shared/httpx"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
)

type API struct {
	svc *Service
}

// NewAPI builds the routes; register them behind auth.Bearer.
func NewAPI(svc *Service) *API {
	return &API{svc: svc}
}

func (a *API) Register(g *echo.Group) {
	g.GET("/today", a.today)
	g.GET("/overview", a.overview)
	g.GET("/overview/version", a.version)
}

type TodayResponse struct {
	User     auth.APIUser  `json:"user"`
	Snapshot TodaySnapshot `json:"snapshot"`
}

type TodaySnapshot struct {
	Range            string             `json:"range"`
	CheckedInToday   bool               `json:"checkedInToday"`
	Streak           int                `json:"streak"`
	GoalActivity7d   int                `json:"goalActivity7d"`
	PendingMemories  int                `json:"pendingMemories"`
	Goals            []Goal             `json:"goals"`
	LastThread       *Thread            `json:"lastThread,omitempty"`
	NextStep         *NextStepResponse  `json:"nextStep,omitempty"`
	Hydration        HydrationResponse  `json:"hydration"`
	Sleep            SleepResponse      `json:"sleep"`
	ActivityCalories float64            `json:"activityCalories"`
	Timeline         []TimelineResponse `json:"timeline"`
	Deltas           DeltasResponse     `json:"deltas"`
	Nudges           []NudgeResponse    `json:"nudges"`
	Briefing         string             `json:"briefing,omitempty"`
	// TodayCheckIn is present only once today's check-in exists.
	TodayCheckIn *TodayCheckIn `json:"todayCheckIn,omitempty"`
}

// TodayCheckIn is today's check-in at a glance, for the Today tile.
type TodayCheckIn struct {
	Mood   int `json:"mood"`
	Energy int `json:"energy"`
	// Stress and SleepQuality are 1–5, absent when not given.
	Stress       *int `json:"stress,omitempty"`
	SleepQuality *int `json:"sleepQuality,omitempty"`
	// Source is where it was first created; open-ended, like CheckIn.source.
	Source string `json:"source"`
	// At is when it was last filed or changed.
	At time.Time `json:"at"`
}

type Goal struct {
	ID             uuid.UUID  `json:"id"`
	Title          string     `json:"title"`
	Category       string     `json:"category"`
	Status         string     `json:"status"`
	TargetDate     *time.Time `json:"targetDate,omitempty"`
	MilestoneTotal int        `json:"milestoneTotal"`
	MilestoneDone  int        `json:"milestoneDone"`
	Progress       *int       `json:"progress,omitempty"`
}

type Thread struct {
	ID        uuid.UUID `json:"id"`
	Title     string    `json:"title"`
	Kind      string    `json:"kind"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type NextStepResponse struct {
	Kind    string `json:"kind"`
	Eyebrow string `json:"eyebrow"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	CTA     string `json:"cta"`
	Href    string `json:"href"`
}

type HydrationResponse struct {
	TodayML  int `json:"todayML"`
	TargetML int `json:"targetML"`
	Percent  int `json:"percent"`
}

type SleepResponse struct {
	Logged          bool `json:"logged"`
	DurationMinutes int  `json:"durationMinutes"`
	Quality         *int `json:"quality,omitempty"`
}

type TimelineResponse struct {
	Kind   string    `json:"kind"`
	Label  string    `json:"label"`
	At     time.Time `json:"at"`
	Title  string    `json:"title"`
	Detail string    `json:"detail,omitempty"`
	Href   string    `json:"href,omitempty"`
	Icon   string    `json:"icon"`
}

type DeltaResponse struct {
	Pct       float64 `json:"pct"`
	Direction int     `json:"direction"`
	HasPrior  bool    `json:"hasPrior"`
}

type DeltasResponse struct {
	Hydration  DeltaResponse `json:"hydration"`
	SleepHours DeltaResponse `json:"sleepHours"`
	Calories   DeltaResponse `json:"calories"`
	CheckIns   DeltaResponse `json:"checkIns"`
}

type NudgeResponse struct {
	ID        uuid.UUID `json:"id"`
	Kind      string    `json:"kind"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Href      string    `json:"href"`
	CreatedAt time.Time `json:"createdAt"`
}

func (a *API) today(c *echo.Context) error {
	ctx := c.Request().Context()
	user := auth.MustUser(ctx)

	rg := timerange.Parse(c.QueryParam("range"), user.Location())
	snapshot, err := a.svc.Load(ctx, user, rg)
	if err != nil {
		return httpx.Fail(err, "Today could not be loaded.")
	}

	return c.JSON(http.StatusOK, TodayResponse{
		User:     auth.ProjectUser(user),
		Snapshot: projectSnapshot(ctx, snapshot),
	})
}

func projectSnapshot(ctx context.Context, snapshot Snapshot) TodaySnapshot {
	step, hasStep := PickNextStep(ctx, snapshot)
	var nextStep *NextStepResponse
	if hasStep {
		nextStep = &NextStepResponse{Kind: step.Kind, Eyebrow: step.Eyebrow, Title: step.Title, Body: step.Body, CTA: step.CTA, Href: step.Href}
	}

	return TodaySnapshot{
		Range:            snapshot.Range.Key,
		CheckedInToday:   snapshot.CheckedInToday,
		Streak:           snapshot.Streak,
		GoalActivity7d:   snapshot.GoalActivity7d,
		PendingMemories:  snapshot.PendingMemories,
		Goals:            projectGoals(snapshot.Goals),
		LastThread:       projectThread(snapshot.LastThread),
		NextStep:         nextStep,
		Hydration:        HydrationResponse{TodayML: snapshot.Hydration.TodayML, TargetML: snapshot.Hydration.TargetML, Percent: snapshot.Hydration.Percent},
		Sleep:            SleepResponse{Logged: snapshot.Sleep.Logged, DurationMinutes: snapshot.Sleep.DurationMinutes, Quality: snapshot.Sleep.Quality},
		ActivityCalories: snapshot.ActivityCalories,
		Timeline:         projectTimeline(ctx, snapshot.Timeline),
		Deltas:           DeltasResponse{Hydration: projectDelta(snapshot.Deltas.Hydration), SleepHours: projectDelta(snapshot.Deltas.SleepHours), Calories: projectDelta(snapshot.Deltas.Calories), CheckIns: projectDelta(snapshot.Deltas.CheckIns)},
		Nudges:           projectNudges(snapshot.Nudges),
		Briefing:         briefingText(snapshot.Briefing),
		TodayCheckIn:     projectTodayCheckIn(snapshot.TodayCheckIn),
	}
}

func projectTodayCheckIn(c *checkins.CheckIn) *TodayCheckIn {
	if c == nil {
		return nil
	}
	source := string(c.Source)
	if source == "" {
		source = string(checkin.SourceUnknown)
	}
	return &TodayCheckIn{
		Mood: c.Mood, Energy: c.Energy,
		Stress: c.Stress, SleepQuality: c.SleepQuality,
		Source: source, At: c.UpdatedAt,
	}
}

func projectGoals(goals []goal.Goal) []Goal {
	out := make([]Goal, len(goals))
	for i, item := range goals {
		var targetDate *time.Time
		if !item.TargetDate.IsZero() {
			targetDate = util.Ptr(item.TargetDate)
		}
		progress, hasProgress := item.Progress()
		var progressPtr *int
		if hasProgress {
			progressPtr = &progress
		}
		out[i] = Goal{ID: item.ID, Title: item.Title, Category: item.Category, Status: item.Status, TargetDate: targetDate, MilestoneTotal: item.MilestoneTotal, MilestoneDone: item.MilestoneDone, Progress: progressPtr}
	}
	return out
}

func projectThread(thread *conversations.Conversation) *Thread {
	if thread == nil {
		return nil
	}
	return &Thread{ID: thread.ID, Title: thread.Title, Kind: thread.Kind, UpdatedAt: thread.UpdatedAt}
}

func projectTimeline(ctx context.Context, entries []Entry) []TimelineResponse {
	out := make([]TimelineResponse, len(entries))
	for i, entry := range entries {
		out[i] = TimelineResponse{Kind: string(entry.Kind), Label: entry.Kind.LabelIn(ctx), At: entry.At, Title: entry.Title, Detail: entry.Detail, Href: entry.Href, Icon: entry.Icon}
	}
	return out
}

func projectDelta(delta Delta) DeltaResponse {
	return DeltaResponse{Pct: delta.Pct, Direction: delta.Direction, HasPrior: delta.HasPrior}
}

func projectNudges(nudges []nudge.Nudge) []NudgeResponse {
	out := make([]NudgeResponse, len(nudges))
	for i, item := range nudges {
		out[i] = NudgeResponse{ID: item.ID, Kind: item.Kind, Title: item.Title, Body: item.Body, Href: item.Href, CreatedAt: item.CreatedAt}
	}
	return out
}

// briefingText is the last text written, also while it is being rewritten or
// when that failed.
func briefingText(briefing *report.Report) string {
	if briefing == nil {
		return ""
	}
	return briefing.Body
}
