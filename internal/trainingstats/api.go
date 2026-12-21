package trainingstats

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/NorthAIProject/north-client/internal/auth"
	"github.com/NorthAIProject/north-client/internal/horizon"
	"github.com/NorthAIProject/north-client/internal/horizon/forecast"
	"github.com/NorthAIProject/north-client/internal/preferences/preference"
	"github.com/NorthAIProject/north-client/internal/shared/httpx"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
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
