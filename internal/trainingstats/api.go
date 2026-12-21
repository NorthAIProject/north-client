package trainingstats

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/NorthAIProject/north-client/internal/auth"
	"github.com/NorthAIProject/north-client/internal/horizon"
	"github.com/NorthAIProject/north-client/internal/horizon/forecast"
	"github.com/NorthAIProject/north-client/internal/preferences/preference"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/httpx"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
	"github.com/NorthAIProject/north-client/internal/trainingstats/tstat"
)

// API is the training statistics for native and web clients. Register
// behind auth.Bearer.
//
// Every status and state is a plain string, never a closed enum: a shipped
// phone build must keep decoding the response when a new one is added.
// Weights are kilograms and girths centimetres whatever the person's units;
// only the sentences are written in their units, which Units names.
type API struct {
	svc *Service
}

func NewAPI(svc *Service) *API { return &API{svc: svc} }

func (a *API) Register(g *echo.Group) {
	g.GET("/training-stats/strength", a.strength)
	g.GET("/training-stats/strength/:key/rep-records", a.repRecords)
	g.GET("/training-stats/body", a.body)
	g.GET("/training-stats/balance", a.balance)
	g.GET("/training-stats/plan", a.plan)
	g.GET("/training-stats/changes", a.changes)
}

// StrengthPointView is one training day of a lift.
type StrengthPointView struct {
	// Date is the person's calendar date, YYYY-MM-DD.
	Date string `json:"date"`
	// E1RMKg is the day's best estimated one-rep max.
	E1RMKg float64 `json:"e1rmKg"`
	// PR marks a day holding a personal record (lift.Records).
	PR bool `json:"pr"`
}

// StrengthLiftView is one lift's estimated max over the window.
type StrengthLiftView struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Slug string `json:"slug,omitempty"`
	// Status is progressing, holding, plateau, sliding or insufficient: the
	// same value GET /horizon gives the lift as plateau.
	Status     string `json:"status"`
	StatusText string `json:"statusText"`
	// ExposuresSincePr is how many sessions since the lift's last record.
	ExposuresSincePr int `json:"exposuresSincePr"`
	// SlopePctPerWeek is the trend over the last eight weeks, in percent of
	// the estimated max per week. Null when the lift is not ready.
	SlopePctPerWeek *float64 `json:"slopePctPerWeek"`
	// State is ready or needs_data. Points are sent either way.
	State  string              `json:"state"`
	Needs  []horizon.NeedView  `json:"needs"`
	Points []StrengthPointView `json:"points"`
	// Read is one sentence on what the chart shows.
	Read string `json:"read"`
}

// StrengthView is the strength block.
type StrengthView struct {
	// Range is the window the points cover: week, month, quarter or year.
	Range string `json:"range"`
	// Units is metric or imperial: what the sentences are written in.
	Units string             `json:"units"`
	Lifts []StrengthLiftView `json:"lifts"`
	// Revisions are the days the plan changed inside the window, oldest
	// first.
	Revisions []RevisionView `json:"revisions"`
}

// RevisionView is one change of plan.
type RevisionView struct {
	// Date is the person's calendar date, YYYY-MM-DD.
	Date string `json:"date"`
	// Kind is generated, edited or switched.
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// MuscleDoseView is one muscle's sets in one week.
type MuscleDoseView struct {
	Muscle string `json:"muscle"`
	Label  string `json:"label"`
	// Sets is the working sets done. A set counts 1 toward a muscle its
	// exercise drives and 0.4 toward one that assists, so it is fractional.
	Sets float64 `json:"sets"`
	// Planned is what the plan asked for, counted the same way, and
	// PlannedLow and PlannedHigh the band around it (0.8 and 1.2 times).
	// All three are null in a week with no plan.
	PlannedLow  *float64 `json:"plannedLow"`
	Planned     *float64 `json:"planned"`
	PlannedHigh *float64 `json:"plannedHigh"`
	// PreviousSets is Sets of the week before.
	PreviousSets float64 `json:"previousSets"`
}

// BalanceWeekView is one week's sets per muscle.
type BalanceWeekView struct {
	// WeekStart is the week's Monday in the person's zone, YYYY-MM-DD.
	WeekStart string           `json:"weekStart"`
	Muscles   []MuscleDoseView `json:"muscles"`
}

// PairSideView is one side of a pair.
type PairSideView struct {
	// Key is push, pull, upper or lower.
	Key   string `json:"key"`
	Label string `json:"label"`
	// Sets is the working sets whose exercise's prime mover is on this side.
	Sets int `json:"sets"`
}

// PairView is two sides of one split over the weeks shown.
type PairView struct {
	// Key is push_pull or upper_lower.
	Key  string       `json:"key"`
	A    PairSideView `json:"a"`
	B    PairSideView `json:"b"`
	Read string       `json:"read"`
}

// LoadWeekView is one week's working sets against the baseline.
type LoadWeekView struct {
	WeekStart string `json:"weekStart"`
	Sets      int    `json:"sets"`
	// Baseline is a usual week's sets: seven times the 28-day weighted
	// average of daily sets as it stood at the end of the week.
	Baseline float64 `json:"baseline"`
}

// LoadView is the weekly load.
type LoadView struct {
	State  string             `json:"state"`
	Needs  []horizon.NeedView `json:"needs"`
	Weekly []LoadWeekView     `json:"weekly"`
	// Position is below, steady or above: the last finished week against
	// its baseline. Empty when State is needs_data.
	Position string `json:"position"`
	Read     string `json:"read"`
}

// BalanceView is the balance block.
type BalanceView struct {
	Units string            `json:"units"`
	Weeks []BalanceWeekView `json:"weeks"`
	Pairs []PairView        `json:"pairs"`
	Load  LoadView          `json:"load"`
	// UnmappedSets is the working sets, over the weeks, whose exercise has
	// no known muscles and so is in no muscle's count.
	UnmappedSets int                `json:"unmappedSets"`
	State        string             `json:"state"`
	Needs        []horizon.NeedView `json:"needs"`
	Read         string             `json:"read"`
}

// PlanWeekView is one week of the plan against what was done.
type PlanWeekView struct {
	WeekStart string `json:"weekStart"`
	// Planned and Done are plan days and how many were finished.
	Planned int `json:"planned"`
	Done    int `json:"done"`
	// SetsPrescribed is the sets the week asked for at its volume, and
	// SetsDone how many were done, capped at prescribed for each exercise.
	SetsPrescribed int `json:"setsPrescribed"`
	SetsDone       int `json:"setsDone"`
	// OnTarget is true when every planned session was done.
	OnTarget bool `json:"onTarget"`
}

// PlanView is the plan block.
type PlanView struct {
	HasPlan bool               `json:"hasPlan"`
	State   string             `json:"state"`
	Needs   []horizon.NeedView `json:"needs"`
	// Weeks is empty without a plan.
	Weeks []PlanWeekView `json:"weeks"`
	// SessionsPct and SetsPct are whole percentages over the weeks counted.
	// Null with nothing planned or prescribed in them.
	SessionsPct *int `json:"sessionsPct"`
	SetsPct     *int `json:"setsPct"`
	// WeeksCounted is the finished weeks that had a plan asking for at
	// least one session; WeeksOnTarget how many of them were on target. The
	// week still running is in Weeks but not counted.
	WeeksOnTarget int            `json:"weeksOnTarget"`
	WeeksCounted  int            `json:"weeksCounted"`
	Revisions     []RevisionView `json:"revisions"`
	Read          string         `json:"read"`
}

// RepRecordView is the heaviest working set done for exactly Reps reps.
type RepRecordView struct {
	Reps     int     `json:"reps"`
	WeightKg float64 `json:"weightKg"`
	// Date is the day it was first done, YYYY-MM-DD.
	Date string `json:"date"`
}

// RepRecordsView is one lift's rep records.
type RepRecordsView struct {
	Units string `json:"units"`
	Key   string `json:"key"`
	Name  string `json:"name"`
	// Rows has one entry per rep count from 1 to 12 the lift has been done
	// for, fewest reps first.
	Rows []RepRecordView `json:"rows"`
}

// WeightPointView is body weight on one day.
type WeightPointView struct {
	Date string  `json:"date"`
	Kg   float64 `json:"kg"`
}

// WeightView is body weight over the window.
type WeightView struct {
	// State is ready or needs_data. Raw and Trend are sent either way.
	State string             `json:"state"`
	Needs []horizon.NeedView `json:"needs"`
	// Raw is the mean of each day's weigh-ins; Trend is the trend on each of
	// those days.
	Raw   []WeightPointView `json:"raw"`
	Trend []WeightPointView `json:"trend"`
	// RatePerWeekKg is how fast the trend is moving, negative when falling.
	// Null without enough recent weigh-ins.
	RatePerWeekKg *float64 `json:"ratePerWeekKg"`
	Read          string   `json:"read"`
}

// GirthPointView is one measurement.
type GirthPointView struct {
	Date string  `json:"date"`
	Cm   float64 `json:"cm"`
}

// MeasurementView is one girth over the window.
type MeasurementView struct {
	// Key is waist, hips, chest, thigh or arm.
	Key    string           `json:"key"`
	Label  string           `json:"label"`
	Points []GirthPointView `json:"points"`
}

// BodyView is the body block.
type BodyView struct {
	Range  string     `json:"range"`
	Units  string     `json:"units"`
	Weight WeightView `json:"weight"`
	// Measurements has an entry for each girth measured in the window.
	Measurements []MeasurementView `json:"measurements"`
}

// ChangeView is one thing that moved between the two periods.
type ChangeView struct {
	// Key says what moved within the family: a lift's key, a muscle key,
	// sessions or trend_weight.
	Key string `json:"key"`
	// Family is strength, dose, adherence or body.
	Family string `json:"family"`
	// Direction is up or down. It is a direction, not a verdict.
	Direction string `json:"direction"`
	// Magnitude is the size of the change in Unit, never negative.
	Magnitude float64 `json:"magnitude"`
	// Unit is percent, sets_per_week, points or kg.
	Unit string `json:"unit"`
	Text string `json:"text"`
}

// ChangesView is the changes block.
type ChangesView struct {
	// Month is the month compared, YYYY-MM.
	Month string             `json:"month"`
	Units string             `json:"units"`
	State string             `json:"state"`
	Needs []horizon.NeedView `json:"needs"`
	// Items has at most five entries, biggest change first. Empty in a
	// month much like the one before.
	Items []ChangeView `json:"items"`
	// Read says which stretches are compared.
	Read string `json:"read"`
}

func (a *API) changes(c *echo.Context) error {
	ctx := c.Request().Context()
	ch, err := a.svc.Changes(ctx, auth.MustUser(ctx), c.QueryParam("month"))
	if errors.Is(err, ErrMonth) {
		msg := i18n.T(ctx, "trainingstats.api.month")
		return httpx.Fail(apperr.FieldErrors{}.Add("month", msg), msg)
	}
	if err != nil {
		return httpx.Fail(err, i18n.T(ctx, "trainingstats.api.changes"))
	}
	return c.JSON(http.StatusOK, ProjectChanges(ctx, ch))
}

// ProjectChanges is the changes block as the API returns it, worded in
// ctx's language.
func ProjectChanges(ctx context.Context, ch Changes) ChangesView {
	tag := i18n.LocaleFrom(ctx)
	out := ChangesView{
		Month: ch.Month.Format("2006-01"), Units: units(ch.Imperial),
		State: state(ch.Ready()), Needs: needs(ctx, ch.Needs()),
		Items: make([]ChangeView, 0, len(ch.Items)),
		Read:  ch.Read().In(tag),
	}
	for _, c := range ch.Items {
		out.Items = append(out.Items, ChangeView{
			Key: c.Key, Family: c.Family, Direction: c.Direction(),
			Magnitude: round(c.Magnitude(), 1), Unit: c.Unit(), Text: c.In(tag, ch.Imperial),
		})
	}
	return out
}

func (a *API) strength(c *echo.Context) error {
	ctx := c.Request().Context()
	st, err := a.svc.Strength(ctx, auth.MustUser(ctx), c.QueryParam("range"))
	if err != nil {
		return httpx.Fail(err, i18n.T(ctx, "trainingstats.api.strength"))
	}
	return c.JSON(http.StatusOK, ProjectStrength(ctx, st))
}

func (a *API) repRecords(c *echo.Context) error {
	ctx := c.Request().Context()
	// A lift typed in by hand is keyed by its name, which can hold spaces; a
	// router handed the raw path would leave them escaped.
	key := c.Param("key")
	if unescaped, err := url.PathUnescape(key); err == nil {
		key = unescaped
	}
	table, err := a.svc.RepRecords(ctx, auth.MustUser(ctx), key)
	if err != nil {
		return httpx.Fail(err, i18n.T(ctx, "trainingstats.api.rep_records"))
	}
	return c.JSON(http.StatusOK, ProjectRepRecords(table))
}

func (a *API) body(c *echo.Context) error {
	ctx := c.Request().Context()
	b, err := a.svc.Body(ctx, auth.MustUser(ctx), c.QueryParam("range"))
	if err != nil {
		return httpx.Fail(err, i18n.T(ctx, "trainingstats.api.body"))
	}
	return c.JSON(http.StatusOK, ProjectBody(ctx, b))
}

func (a *API) balance(c *echo.Context) error {
	ctx := c.Request().Context()
	weeks, err := weeksParam(c, DefaultBalanceWeeks)
	if err != nil {
		return err
	}
	b, err := a.svc.Balance(ctx, auth.MustUser(ctx), weeks)
	if err != nil {
		return httpx.Fail(err, i18n.T(ctx, "trainingstats.api.balance"))
	}
	return c.JSON(http.StatusOK, ProjectBalance(ctx, b))
}

func (a *API) plan(c *echo.Context) error {
	ctx := c.Request().Context()
	weeks, err := weeksParam(c, DefaultPlanWeeks)
	if err != nil {
		return err
	}
	p, err := a.svc.Plan(ctx, auth.MustUser(ctx), weeks)
	if err != nil {
		return httpx.Fail(err, i18n.T(ctx, "trainingstats.api.plan"))
	}
	return c.JSON(http.StatusOK, ProjectPlan(ctx, p))
}

// weeksParam reads ?weeks=, a whole number from 1 to MaxWeeks, or fallback
// when it is not given.
func weeksParam(c *echo.Context, fallback int) (int, error) {
	raw := c.QueryParam("weeks")
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > MaxWeeks {
		msg := i18n.Tf(c.Request().Context(), "trainingstats.api.weeks", MaxWeeks)
		return 0, httpx.Fail(apperr.FieldErrors{}.Add("weeks", msg), msg)
	}
	return n, nil
}

// ProjectStrength is the strength block as the API returns it, worded in
// ctx's language.
func ProjectStrength(ctx context.Context, st Strength) StrengthView {
	tag := i18n.LocaleFrom(ctx)
	out := StrengthView{Range: st.Range.Key, Units: units(st.Imperial), Lifts: make([]StrengthLiftView, 0, len(st.Lifts))}
	for _, l := range st.Lifts {
		v := StrengthLiftView{
			Key: l.Key, Name: l.Name, Slug: l.Slug,
			Status: l.Status, StatusText: i18n.T(ctx, "horizon.plateau."+l.Status),
			ExposuresSincePr: l.ExposuresSincePR,
			State:            state(l.Ready()),
			Needs:            needs(ctx, l.Needs),
			Points:           make([]StrengthPointView, 0, len(l.Points)),
			Read:             l.Read().In(tag, st.Imperial),
		}
		if l.HasSlope {
			slope := round(l.SlopePctPerWeek, 2)
			v.SlopePctPerWeek = &slope
		}
		for _, p := range l.Points {
			v.Points = append(v.Points, StrengthPointView{Date: date(p.At, st.Range.Location()), E1RMKg: round(p.E1RMKg, 1), PR: p.PR})
		}
		out.Lifts = append(out.Lifts, v)
	}
	out.Revisions = revisionViews(tag, st.Revisions, st.Range.Location())
	return out
}

func revisionViews(tag string, revisions []tstat.Revision, loc *time.Location) []RevisionView {
	out := make([]RevisionView, 0, len(revisions))
	for _, r := range revisions {
		out = append(out, RevisionView{Date: date(r.At, loc), Kind: r.Kind, Text: r.In(tag)})
	}
	return out
}

// ProjectBalance is the balance block as the API returns it, worded in
// ctx's language.
func ProjectBalance(ctx context.Context, b Balance) BalanceView {
	tag := i18n.LocaleFrom(ctx)
	out := BalanceView{
		Units: units(b.Imperial),
		Weeks: make([]BalanceWeekView, 0, len(b.Weeks)),
		Pairs: make([]PairView, 0, len(b.Pairs)),
		Load: LoadView{
			State:    state(b.Load.Ready()),
			Needs:    needs(ctx, b.LoadNeeds()),
			Weekly:   make([]LoadWeekView, 0, len(b.Load.Weekly)),
			Position: b.Load.Position(),
			Read:     b.Load.Read().In(tag),
		},
		UnmappedSets: b.UnmappedSets,
		State:        state(b.Ready()),
		Needs:        needs(ctx, b.Needs()),
		Read:         b.Last.In(tag),
	}
	for _, w := range b.Weeks {
		week := BalanceWeekView{WeekStart: date(w.Start, b.Location), Muscles: make([]MuscleDoseView, 0, len(w.Muscles))}
		for _, d := range w.Muscles {
			m := MuscleDoseView{
				Muscle: d.Muscle, Label: tstat.MuscleLabel(tag, d.Muscle),
				Sets: round(d.Sets, 1), PreviousSets: round(d.Previous, 1),
			}
			if d.HasPlan {
				planned := round(d.Planned, 1)
				low, high := tstat.Band(d.Planned)
				m.Planned, m.PlannedLow, m.PlannedHigh = &planned, &low, &high
			}
			week.Muscles = append(week.Muscles, m)
		}
		out.Weeks = append(out.Weeks, week)
	}
	for _, p := range b.Pairs {
		out.Pairs = append(out.Pairs, PairView{
			Key:  p.Key,
			A:    PairSideView{Key: p.AKey, Label: tstat.SideLabel(tag, p.AKey), Sets: p.A},
			B:    PairSideView{Key: p.BKey, Label: tstat.SideLabel(tag, p.BKey), Sets: p.B},
			Read: p.In(tag),
		})
	}
	for _, w := range b.Load.Weekly {
		out.Load.Weekly = append(out.Load.Weekly, LoadWeekView{WeekStart: date(w.Start, b.Location), Sets: w.Sets, Baseline: round(w.Baseline, 1)})
	}
	return out
}

// ProjectPlan is the plan block as the API returns it, worded in ctx's
// language.
func ProjectPlan(ctx context.Context, p PlanStats) PlanView {
	tag := i18n.LocaleFrom(ctx)
	out := PlanView{
		HasPlan:       p.HasPlan,
		State:         state(p.Ready()),
		Needs:         needs(ctx, p.Needs()),
		Weeks:         make([]PlanWeekView, 0, len(p.Weeks)),
		WeeksOnTarget: p.Total.WeeksOnTarget,
		WeeksCounted:  p.Total.WeeksCounted,
		Revisions:     revisionViews(tag, p.Revisions, p.Location),
		Read:          p.Read().In(tag),
	}
	if pct, ok := p.Total.SessionsPct(); ok {
		out.SessionsPct = &pct
	}
	if pct, ok := p.Total.SetsPct(); ok {
		out.SetsPct = &pct
	}
	for _, w := range p.Weeks {
		out.Weeks = append(out.Weeks, PlanWeekView{
			WeekStart: date(w.Start, p.Location), Planned: w.Planned, Done: w.Done,
			SetsPrescribed: w.SetsPrescribed, SetsDone: w.SetsDone, OnTarget: w.OnTarget(),
		})
	}
	return out
}

// ProjectRepRecords is a lift's rep records as the API returns them.
func ProjectRepRecords(t RepRecordTable) RepRecordsView {
	out := RepRecordsView{Units: units(t.Imperial), Key: t.Key, Name: t.Name, Rows: make([]RepRecordView, 0, len(t.Rows))}
	for _, r := range t.Rows {
		// A log date is a calendar day with no zone: read it as it is.
		out.Rows = append(out.Rows, RepRecordView{Reps: r.Reps, WeightKg: round(r.WeightKg, 2), Date: r.On.Format(time.DateOnly)})
	}
	return out
}

// ProjectBody is the body block as the API returns it, worded in ctx's
// language.
func ProjectBody(ctx context.Context, b Body) BodyView {
	loc := b.Range.Location()
	w := b.Weight
	weight := WeightView{
		State: state(w.Ready()),
		Needs: needs(ctx, w.Needs()),
		Raw:   weightPoints(w.Raw, loc),
		Trend: weightPoints(w.Trend, loc),
		Read:  w.Read().In(i18n.LocaleFrom(ctx), b.Imperial),
	}
	if w.HasRate {
		rate := round(w.RateKgPerWeek, 2)
		weight.RatePerWeekKg = &rate
	}
	out := BodyView{Range: b.Range.Key, Units: units(b.Imperial), Weight: weight, Measurements: make([]MeasurementView, 0, len(b.Girths))}
	for _, g := range b.Girths {
		m := MeasurementView{Key: g.Key, Label: i18n.T(ctx, "trainingstats.girth."+g.Key), Points: make([]GirthPointView, 0, len(g.Points))}
		for _, p := range g.Points {
			m.Points = append(m.Points, GirthPointView{Date: date(p.At, loc), Cm: round(p.Value, 1)})
		}
		out.Measurements = append(out.Measurements, m)
	}
	return out
}

func weightPoints(points []forecast.Point, loc *time.Location) []WeightPointView {
	out := make([]WeightPointView, 0, len(points))
	for _, p := range points {
		out = append(out, WeightPointView{Date: date(p.At, loc), Kg: round(p.Value, 2)})
	}
	return out
}

// needs words what is missing, in Horizon's shape and with its codes.
func needs(ctx context.Context, in []forecast.Need) []horizon.NeedView {
	out := make([]horizon.NeedView, 0, len(in))
	for _, n := range in {
		v := horizon.NeedView{Code: n.Code, Have: n.Have, Want: n.Want}
		switch n.Code {
		case forecast.NeedLiftSessions:
			v.Text = i18n.Tf(ctx, "trainingstats.need.lift_sessions", n.Have, n.Want, n.Subject)
		case forecast.NeedLiftRecent:
			v.Text = i18n.Tf(ctx, "trainingstats.need.lift_recent", n.Subject)
		case NeedSets, NeedLoadRecent, NeedPlan, NeedPlanWeeks, NeedChangesData:
			// Nothing to count: the sentence carries no numbers.
			v.Text = i18n.T(ctx, "trainingstats.need."+n.Code)
		default:
			v.Text = i18n.Tf(ctx, "trainingstats.need."+n.Code, n.Have, n.Want)
		}
		out = append(out, v)
	}
	return out
}

func state(ready bool) string {
	if ready {
		return StateReady
	}
	return StateNeedsData
}

func units(imperial bool) string {
	if imperial {
		return preference.UnitsImperial
	}
	return preference.UnitsMetric
}

func date(t time.Time, loc *time.Location) string { return t.In(loc).Format(time.DateOnly) }

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}
