package workouts

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/activity/activity"
	"github.com/NorthAIProject/north-client/internal/lifts/lift"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/timerange"
	"github.com/NorthAIProject/north-client/internal/users"
	"github.com/NorthAIProject/north-client/internal/workouts/plan"
)

// The week as someone looks back and ahead on it: what each day's session
// came to, and moving, skipping or putting one back. These change one week
// and never the plan.

// Session states, as GET /training/week reports them. Clients treat one they
// do not know as planned.
const (
	StatePlanned   = "planned"
	StateActive    = "active" // being trained right now
	StateCompleted = "completed"
	StateMissed    = "missed"
	StateSkipped   = plan.Skipped
	StateMoved     = plan.Moved
)

// SessionSource finds the sessions behind a week: the one that finished each
// weekday, and the weekday of one still running. activity.Service is one.
type SessionSource interface {
	WeekSessions(ctx context.Context, userID uuid.UUID, loc *time.Location, now time.Time) (finished map[string]activity.Session, running string, err error)
}

// CardSource counts what was lifted in finished sessions. lifts.Service is one.
type CardSource interface {
	CardsFor(ctx context.Context, ownerIDs, sessionIDs []uuid.UUID) (map[uuid.UUID]lift.Card, error)
}

// WithReceipts lets Board say which session is under way and what the
// finished ones came to. Without it a finished day is only completed.
func (s *Service) WithReceipts(sessions SessionSource, cards CardSource) *Service {
	s.sessions, s.cards = sessions, cards
	return s
}

// Receipt is what a finished session came to.
type Receipt struct {
	SessionID uuid.UUID
	Minutes   int
	// SetsDone are the working sets logged, of SetsPlanned asked for. Zero
	// when the session was timed without logging sets.
	SetsDone    int
	SetsPlanned int
	VolumeKg    float64
}

// BoardDay is one day of a week with what became of its session.
type BoardDay struct {
	WeekDay
	State   string
	Receipt *Receipt
}

// State is what became of d's session as of now. running is the weekday of a
// session under way, or empty.
func (d WeekDay) State(now time.Time, running string) string {
	switch {
	// Trained after all counts for a skipped day. A moved session is trained
	// where it went, so its old day stays moved.
	case d.Completed && d.Outcome != plan.Moved:
		return StateCompleted
	case d.Outcome != "":
		return d.Outcome
	case running != "" && d.Weekday == running:
		return StateActive
	case !d.BeforeStart && d.Date.Before(timerange.StartOfDay(now.In(d.Date.Location()))):
		return StateMissed
	default:
		return StatePlanned
	}
}

// Board is week with every session's state: the days it trains, and the days
// whose session left. week is one this service answered with: the one
// containing now, the one after, or a past one from WeekOf.
func (s *Service) Board(ctx context.Context, user users.User, now time.Time, week WeekProgress) (days, left []BoardDay, err error) {
	now = now.In(user.Location())
	var finished map[string]activity.Session
	var running string
	if s.sessions != nil && len(week.Days)+len(week.Left) > 0 && !now.Before(week.Start) {
		at := now
		if !now.Before(timerange.AddDays(week.Start, 7)) {
			at = week.Start.Add(12 * time.Hour)
		}
		if finished, running, err = s.sessions.WeekSessions(ctx, user.ID, user.Location(), at); err != nil {
			return nil, nil, err
		}
	}
	board := func(in []WeekDay) []BoardDay {
		out := make([]BoardDay, 0, len(in))
		for _, d := range in {
			out = append(out, BoardDay{WeekDay: d, State: d.State(now, running)})
		}
		return out
	}
	days, left = board(week.Days), board(week.Left)

	var ids []uuid.UUID
	for _, d := range append(days[:len(days):len(days)], left...) {
		if session, ok := finished[d.Weekday]; ok && d.State == StateCompleted {
			ids = append(ids, session.ID)
		}
	}
	if len(ids) == 0 {
		return days, left, nil
	}
	cards := map[uuid.UUID]lift.Card{}
	if s.cards != nil {
		if cards, err = s.cards.CardsFor(ctx, []uuid.UUID{user.ID}, ids); err != nil {
			return nil, nil, err
		}
	}
	for _, rows := range [][]BoardDay{days, left} {
		for i, d := range rows {
			session, ok := finished[d.Weekday]
			if !ok || d.State != StateCompleted {
				continue
			}
			receipt := &Receipt{
				SessionID: session.ID,
				Minutes:   int(math.Round(session.Elapsed(*session.EndedAt).Minutes())),
				SetsDone:  cards[session.ID].Sets, VolumeKg: cards[session.ID].VolumeKg,
			}
			for _, e := range d.Day.Exercises {
				receipt.SetsPlanned += e.Sets
			}
			rows[i].Receipt = receipt
		}
	}
	return days, left, nil
}

// MoveSession moves this week's untrained session on weekday from to weekday
// to, leaving every other day exactly as it was.
func (s *Service) MoveSession(ctx context.Context, user users.User, now time.Time, from, to string) (WeekProgress, error) {
	return s.decide(ctx, user, now, func(week plan.Week, today int, done []string) (plan.Week, error) {
		return week.Move(from, to, today, done)
	})
}

// SkipSession lets this week's session on weekday go. Unlike a missed one it
// does not come back next week.
func (s *Service) SkipSession(ctx context.Context, user users.User, now time.Time, weekday string) (WeekProgress, error) {
	return s.decide(ctx, user, now, func(week plan.Week, _ int, done []string) (plan.Week, error) {
		return week.Skip(weekday, done)
	})
}

// UndoSession puts the session that was moved or skipped from weekday back.
func (s *Service) UndoSession(ctx context.Context, user users.User, now time.Time, weekday string) (WeekProgress, error) {
	return s.decide(ctx, user, now, func(week plan.Week, _ int, done []string) (plan.Week, error) {
		return week.Undo(weekday, done)
	})
}

// decide changes the week containing now by one of plan.Week's rules. What a
// rule refuses is a validation error that still matches the rule's own.
func (s *Service) decide(ctx context.Context, user users.User, now time.Time, rule func(week plan.Week, today int, done []string) (plan.Week, error)) (WeekProgress, error) {
	now = now.In(user.Location())
	start := activity.WeekStart(now, user.Location())
	stored, err := s.currentWeek(ctx, user, start)
	if err != nil {
		return WeekProgress{}, err
	}
	done, err := s.completedIn(ctx, user, now)
	if err != nil {
		return WeekProgress{}, err
	}
	week, err := rule(stored.Week(), plan.WeekPosition(now.Weekday().String()), done)
	if err != nil {
		return WeekProgress{}, errors.Join(apperr.ErrValidation, err)
	}
	if err := s.repo.UpsertWeek(ctx, user.ID, StoredWeek{Start: start, Slots: week.Slots, Left: week.Left, Custom: true}); err != nil {
		return WeekProgress{}, err
	}
	return s.WeekProgress(ctx, user, now)
}
