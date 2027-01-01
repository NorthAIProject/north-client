package workouts

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	"github.com/NorthAIProject/north-client/internal/auth"
	"github.com/NorthAIProject/north-client/internal/shared/echox"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/httpx"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
	"github.com/NorthAIProject/north-client/internal/workouts/plan"
)

// The week a native client shows and changes: which days train, and what.
// ?week=next addresses next week instead of this one.

type TrainingWeek struct {
	// WeekStart is the week's Monday, YYYY-MM-DD.
	WeekStart string `json:"weekStart"`
	// Custom is a week someone changed rather than the plan's usual week.
	Custom     bool   `json:"custom"`
	WeekVolume string `json:"weekVolume"`
	// Days are the days the week trains, a missed one included.
	Days []WeekSession `json:"days"`
	// Sessions is Days plus the days whose session was moved or skipped, in
	// date order: the whole week as it went. A weekday is listed twice when
	// its session was skipped and another one moved there. Days from before
	// the plan was taken up, never asked for, are left out.
	Sessions []WeekSession `json:"sessions"`
	// Next is the session to train next, which may be next week's.
	Next *WeekSession `json:"next,omitempty"`
}

type WeekSession struct {
	Weekday string `json:"weekday"`
	// Date is YYYY-MM-DD.
	Date string `json:"date"`
	// PlanID and DayIndex locate the session: GET /training/plans/{planId}
	// and its days[dayIndex]. Start a guided workout for it with planWeekday
	// set to weekday, not to the plan day's own weekday.
	PlanID        uuid.UUID `json:"planId"`
	PlanName      string    `json:"planName"`
	DayIndex      int       `json:"dayIndex"`
	Focus         string    `json:"focus"`
	StartTime     string    `json:"startTime,omitempty"`
	ExerciseCount int       `json:"exerciseCount"`
	Completed     bool      `json:"completed"`
	IsNext        bool      `json:"isNext"`
	// Label is the name to show: focus without its A or B when the plan's
	// lettered days are one session twice. Edits still go by focus.
	Label string `json:"label"`
	// State is planned, active, completed, missed, skipped or moved, and may
	// grow. Treat an unknown value as planned.
	State string `json:"state"`
	// MovedTo is the weekday a moved session went to.
	MovedTo string `json:"movedTo,omitempty"`
	// Receipt is what a completed session came to, when it was timed.
	Receipt *SessionReceipt `json:"receipt,omitempty"`
}

type SessionReceipt struct {
	// SessionID opens the workout: GET /lifts/sessions/{id}/recap.
	SessionID uuid.UUID `json:"sessionId"`
	Minutes   int       `json:"minutes"`
	// SetsDone is 0 for a workout timed without logging sets.
	SetsDone    int     `json:"setsDone"`
	SetsPlanned int     `json:"setsPlanned"`
	VolumeKg    float64 `json:"volumeKg"`
}

// SessionMove is where this week's session goes.
type SessionMove struct {
	// To is an English weekday name, today or later, with no session on it.
	To string `json:"to"`
}

type WeekRequest struct {
	// Weekdays are the days to train. Empty with days set asks for suggested
	// days; both empty is a rest week.
	Weekdays []string `json:"weekdays"`
	Days     int      `json:"days,omitempty"`
	// PlanID is the plan whose sessions fill the days; absent is the plan
	// being followed.
	PlanID *uuid.UUID `json:"planId,omitempty"`
	// Assignments pin a day to a session of any saved plan.
	Assignments []WeekAssignment `json:"assignments,omitempty"`
}

type WeekAssignment struct {
	Weekday  string    `json:"weekday"`
	PlanID   uuid.UUID `json:"planId"`
	DayIndex int       `json:"dayIndex"`
}

type WeekSuggestion struct {
	Week TrainingWeek `json:"week"`
	// MatchingPlans are saved plans written for exactly the chosen number of
	// days, to offer instead.
	MatchingPlans []PlanSummary `json:"matchingPlans"`
}

func (a *API) showWeek(c *echo.Context) error {
	ctx := c.Request().Context()
	user := auth.MustUser(ctx)
	var (
		progress WeekProgress
		err      error
	)
	if wantsNextWeek(c.Request()) {
		progress, err = a.svc.NextWeek(ctx, user, time.Now())
	} else {
		progress, err = a.svc.WeekProgress(ctx, user, time.Now())
	}
	if err != nil {
		return httpx.Fail(err, "This week could not be loaded.")
	}
	return a.writeWeek(c, progress)
}

func (a *API) setWeek(c *echo.Context) error {
	change, err := readWeekChange(c)
	if err != nil {
		return err
	}
	ctx := c.Request().Context()
	progress, err := a.svc.SetWeek(ctx, auth.MustUser(ctx), time.Now(), change)
	if err != nil {
		return httpx.Fail(err, "That week could not be saved.")
	}
	return a.writeWeek(c, progress)
}

func (a *API) suggestWeek(c *echo.Context) error {
	change, err := readWeekChange(c)
	if err != nil {
		return err
	}
	ctx := c.Request().Context()
	user := auth.MustUser(ctx)
	progress, err := a.svc.SuggestWeek(ctx, user, time.Now(), change)
	if err != nil {
		return httpx.Fail(err, "No week could be suggested.")
	}
	matching, err := a.svc.PlansWithDays(ctx, user.ID, len(progress.Days))
	if err != nil {
		return httpx.Fail(err, "No week could be suggested.")
	}
	week, err := a.week(c, progress)
	if err != nil {
		return httpx.Fail(err, "No week could be suggested.")
	}
	out := WeekSuggestion{Week: week, MatchingPlans: make([]PlanSummary, 0, len(matching))}
	for _, p := range matching {
		out.MatchingPlans = append(out.MatchingPlans, projectSummary(p))
	}
	return c.JSON(http.StatusOK, out)
}

func (a *API) resetWeek(c *echo.Context) error {
	ctx := c.Request().Context()
	progress, err := a.svc.ResetWeek(ctx, auth.MustUser(ctx), time.Now(), wantsNextWeek(c.Request()))
	if err != nil {
		return httpx.Fail(err, "That week could not be reset.")
	}
	return a.writeWeek(c, progress)
}

func (a *API) moveSession(c *echo.Context) error {
	var req SessionMove
	if err := echox.BindJSON(c, &req, httpx.ReadOptions{MaxBytes: 1 << 10}, "The request body must say which day to move to."); err != nil {
		return err
	}
	ctx := c.Request().Context()
	progress, err := a.svc.MoveSession(ctx, auth.MustUser(ctx), time.Now(), c.Param("weekday"), req.To)
	return a.decided(c, progress, err)
}

func (a *API) skipSession(c *echo.Context) error {
	ctx := c.Request().Context()
	progress, err := a.svc.SkipSession(ctx, auth.MustUser(ctx), time.Now(), c.Param("weekday"))
	return a.decided(c, progress, err)
}

func (a *API) undoSession(c *echo.Context) error {
	ctx := c.Request().Context()
	progress, err := a.svc.UndoSession(ctx, auth.MustUser(ctx), time.Now(), c.Param("weekday"))
	return a.decided(c, progress, err)
}

// decided answers a move, skip or undo with the week it made, or with why it
// was refused.
func (a *API) decided(c *echo.Context, progress WeekProgress, err error) error {
	if err == nil {
		return a.writeWeek(c, progress)
	}
	ctx := c.Request().Context()
	for reason, key := range refusals {
		if errors.Is(err, reason) {
			message := i18n.T(ctx, key)
			return httpx.Fail(apperr.FieldErrors{}.Add("weekday", message), message)
		}
	}
	return httpx.Fail(err, i18n.T(ctx, "workouts.week.refused"))
}

// refusals is what to say for each reason plan.Week gives.
var refusals = map[error]string{
	plan.ErrNotADay:       "workouts.week.refused.notaday",
	plan.ErrNoSession:     "workouts.week.refused.nosession",
	plan.ErrTrained:       "workouts.week.refused.trained",
	plan.ErrDayPassed:     "workouts.week.refused.passed",
	plan.ErrDayTaken:      "workouts.week.refused.taken",
	plan.ErrNothingToUndo: "workouts.week.refused.nothing",
	plan.ErrChangedSince:  "workouts.week.refused.changed",
}

// writeWeek answers with a week and what became of each of its sessions.
func (a *API) writeWeek(c *echo.Context, progress WeekProgress) error {
	week, err := a.week(c, progress)
	if err != nil {
		return httpx.Fail(err, "This week could not be loaded.")
	}
	return c.JSON(http.StatusOK, week)
}

func (a *API) week(c *echo.Context, progress WeekProgress) (TrainingWeek, error) {
	ctx := c.Request().Context()
	days, left, err := a.svc.Board(ctx, auth.MustUser(ctx), time.Now(), progress)
	if err != nil {
		return TrainingWeek{}, err
	}
	return projectWeek(progress, days, left), nil
}

func (a *API) activatePlan(c *echo.Context) error {
	id, err := echox.UUIDParam(c, "planID")
	if err != nil {
		return err
	}
	ctx := c.Request().Context()
	active, err := a.svc.SetActivePlan(ctx, auth.MustUser(ctx), id)
	if err != nil {
		return httpx.Fail(err, "That plan could not be followed.")
	}
	return a.writePlan(c, active.ID, http.StatusOK)
}

func readWeekChange(c *echo.Context) (WeekChange, error) {
	var req WeekRequest
	if err := echox.BindJSON(c, &req, httpx.ReadOptions{MaxBytes: 8 << 10}, "The request body must be a training week."); err != nil {
		return WeekChange{}, err
	}
	change := WeekChange{Weekdays: req.Weekdays, Days: req.Days, PlanID: req.PlanID, NextWeek: wantsNextWeek(c.Request())}
	if len(req.Assignments) > 0 {
		change.Assign = make(map[string]SessionRef, len(req.Assignments))
		for _, a := range req.Assignments {
			change.Assign[a.Weekday] = SessionRef{PlanID: a.PlanID, DayIndex: a.DayIndex}
		}
	}
	return change, nil
}

// wantsNextWeek is shared with the browser week page.
func wantsNextWeek(r *http.Request) bool {
	return r.URL.Query().Get("week") == "next"
}

func projectWeek(p WeekProgress, days, left []BoardDay) TrainingWeek {
	out := TrainingWeek{
		WeekStart:  p.Start.Format(time.DateOnly),
		Custom:     p.Custom,
		WeekVolume: string(weekVolume(p.Volume)),
		Days:       make([]WeekSession, 0, len(days)),
		Sessions:   make([]WeekSession, 0, len(days)+len(left)),
	}
	next := BoardDay{WeekDay: p.NextDay, State: StatePlanned}
	for _, d := range days {
		session := projectSession(d)
		if p.HasNext && p.NextDay.Date.Equal(d.Date) {
			session.IsNext, next = true, d
		}
		out.Days = append(out.Days, session)
		if !d.BeforeStart || d.Completed {
			out.Sessions = append(out.Sessions, session)
		}
	}
	for _, d := range left {
		out.Sessions = append(out.Sessions, projectSession(d))
	}
	slices.SortStableFunc(out.Sessions, func(a, b WeekSession) int { return strings.Compare(a.Date, b.Date) })
	if p.HasNext {
		next := projectSession(next)
		next.IsNext = true
		out.Next = &next
	}
	return out
}

func projectSession(d BoardDay) WeekSession {
	out := WeekSession{
		Weekday: d.Weekday, Date: d.Date.Format(time.DateOnly),
		PlanID: d.PlanID, PlanName: d.PlanName, DayIndex: d.DayIndex,
		Focus: d.Day.Focus, StartTime: d.Day.StartTime, ExerciseCount: len(d.Day.Exercises),
		Completed: d.Completed, Label: d.Label, State: d.State, MovedTo: d.MovedTo,
	}
	if r := d.Receipt; r != nil {
		out.Receipt = &SessionReceipt{
			SessionID: r.SessionID, Minutes: r.Minutes,
			SetsDone: r.SetsDone, SetsPlanned: r.SetsPlanned, VolumeKg: r.VolumeKg,
		}
	}
	return out
}
