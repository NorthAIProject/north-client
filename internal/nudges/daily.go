package nudges

import (
	"context"
	"log/slog"
	"time"

	"github.com/NorthAIProject/north-client/internal/users"
)

const (
	// morningHour is the local hour the day's first notes go out: the
	// check-in ask and today's session. The sweep is hourly on the hour, so
	// they land at six. Without an hour they went out at midnight, on the
	// first sweep of the day.
	morningHour = 6
	// dailyCheckInEnd is the local hour the check-in ask stops. Quiet hours or
	// a worker that was down can push it past six; after noon the evening
	// notes speak instead.
	dailyCheckInEnd = 12

	// dailyCheckInDays is how many silent local days in a row it asks on.
	dailyCheckInDays = 7
	// longSilenceDays is the silence from which it asks once a week, and says
	// how long it has been.
	longSilenceDays = 14
)

// earlierCheckInAsks are the morning asks today's replaces in the bell. The
// last two are no longer raised, but people still have them open.
var earlierCheckInAsks = []string{KindDailyCheckIn, KindUsualTime, KindMissedCheckIn}

// beforeMorning reports whether it is still too early for a note that is due
// on a day rather than at a time. The day starts at local midnight and so does
// the first sweep that sees it. Times people chose themselves (medication,
// meals, their evening hour) are not held back by this.
func beforeMorning(user users.User, now time.Time) bool {
	return now.In(user.Location()).Hour() < morningHour
}

// evalDailyCheckIn asks for today's check-in, once, in the person's morning.
//
// It does not count against the evening's one ask: somebody who let the
// morning go by may still hear from the streak warning, the crew note or the
// reflection, but only from one of them.
func (s *Service) evalDailyCheckIn(ctx context.Context, user users.User, today, now time.Time) (int, error) {
	if s.checkins == nil {
		return 0, nil
	}
	if hour := now.In(user.Location()).Hour(); hour < morningHour || hour >= dailyCheckInEnd {
		return 0, nil
	}

	last, ok, err := s.checkins.LatestLocalDate(ctx, user.ID)
	if err != nil {
		return 0, err
	}
	// Nobody who has never checked in has a last one to count from, so the
	// day they joined stands in.
	if !ok {
		last = onboardedLocal(user, today)
	}
	quiet := daysBetween(last, today)
	if !dailyCheckInDue(quiet) {
		return 0, nil
	}

	run, err := s.checkins.RunAt(ctx, user, now)
	if err != nil {
		return 0, err
	}
	// Gain-framed: "day 9 is waiting", never what is about to be lost. That
	// line belongs to the evening.
	body := text(user, "nudges.daily.body")
	switch {
	case ok && quiet >= longSilenceDays:
		body = text(user, "nudges.daily.body.days", quiet)
	case s.restsToday(ctx, user, today):
		body = text(user, "nudges.daily.body.rest")
	case run.Current > 0:
		body = text(user, "nudges.daily.body.run", run.Current+1)
	}

	day := today.Format("2006-01-02")
	_, inserted, err := s.Raise(ctx, user, Draft{
		Kind:      KindDailyCheckIn,
		DedupeKey: day,
		Title:     text(user, "nudges.daily.title"),
		Body:      body,
		Href:      "/app/check-ins",
	})
	if err != nil || !inserted {
		return 0, err
	}
	// One ask in the bell, today's, not a row for every morning ignored.
	return 1, s.repo.DismissBefore(ctx, user.ID, earlierCheckInAsks, day)
}

// restsToday reports whether the person's plan gives them today off. That is
// the day with no session to bring them here, so the ask is about the rest
// instead. Only the wording hangs on it: if it cannot be told, the usual ask
// goes out.
func (s *Service) restsToday(ctx context.Context, user users.User, today time.Time) bool {
	if s.training == nil {
		return false
	}
	rest, err := s.training.RestToday(ctx, user, today)
	if err != nil {
		slog.Default().Warn("nudges: could not tell whether today is a rest day",
			"error", err,
			"user_id", user.ID)
		return false
	}
	return rest
}

// dailyCheckInDue reports whether a silence of this many local days is one to
// ask on: each of the first seven, then the fourteenth and every seventh.
//
// Not daily for ever. Production once sent one person the same note sixteen
// mornings in a row, and by then a note like that is furniture. A check-in
// starts the count again.
func dailyCheckInDue(quiet int) bool {
	if quiet >= longSilenceDays {
		return quiet%7 == 0
	}
	return quiet >= 1 && quiet <= dailyCheckInDays
}

// askedThisEvening reports whether one of the evening's asks for today's
// check-in has already gone out. They share one slot.
func (s *Service) askedThisEvening(ctx context.Context, user users.User, today time.Time) (bool, error) {
	n, err := s.repo.CountForDay(ctx, user.ID, eveningAsks, today.Format("2006-01-02"))
	return n > 0, err
}
