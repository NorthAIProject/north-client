package nudges_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/notifications"
	"github.com/NorthAIProject/north-client/internal/nudges"
	"github.com/NorthAIProject/north-client/internal/shared/database/testdb"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/users"
)

// pushSpy stands in for internal/push. It records what it was asked to send and
// answers with a fixed delivered count.
type pushSpy struct {
	delivered int
	sent      []pushCall
}

type pushCall struct {
	userID            uuid.UUID
	title, body, href string
	category          string
}

func (p *pushSpy) Send(_ context.Context, userID uuid.UUID, title, body, href, category string) (int, error) {
	p.sent = append(p.sent, pushCall{userID: userID, title: title, body: body, href: href, category: category})
	return p.delivered, nil
}

type funnelSpy struct {
	delivered []string // kind/channel
	opened    []string
}

func (f *funnelSpy) NudgeDelivered(_ context.Context, _ uuid.UUID, kind, channel string) {
	f.delivered = append(f.delivered, kind+"/"+channel)
}

func (f *funnelSpy) NudgeOpened(_ context.Context, _ uuid.UUID, kind, channel string) {
	f.opened = append(f.opened, kind+"/"+channel)
}

// noon is safely outside the default quiet hours in UTC, which is the zone
// seedUser gives every account.
var noon = time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)

func TestRaiseSendsToBrowsersThroughTheOpenLink(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := seedUser(t, pool, "nudge-push@north.test")
	pushes := &pushSpy{delivered: 1}
	funnel := &funnelSpy{}
	svc := newStore(pool).WithClock(freeze(noon)).WithPush(pushes).WithFunnel(funnel)

	n, created, err := svc.Raise(ctx, user, nudges.Draft{
		Kind:      nudges.KindMissedCheckIn,
		DedupeKey: "2026-09-02",
		Title:     "Check in with yourself",
		Body:      "It has been 3 days since your last check-in.",
		Href:      "/app/check-ins",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("first raise should create")
	}

	if len(pushes.sent) != 1 {
		t.Fatalf("push sent %d times, want 1", len(pushes.sent))
	}
	got := pushes.sent[0]
	if got.userID != user.ID || got.title != "Check in with yourself" || !strings.Contains(got.body, "3 days") {
		t.Fatalf("push carried %+v", got)
	}
	// Not the nudge's own href: the tap has to pass through /open so the
	// server can count it before redirecting to /app/check-ins.
	want := "/app/nudges/" + n.ID.String() + "/open?from=push"
	if got.href != want {
		t.Fatalf("push href = %q, want %q", got.href, want)
	}
	// A check-in nudge carries the category that puts mood buttons under it.
	if got.category != nudges.CategoryCheckIn {
		t.Fatalf("push category = %q, want %q", got.category, nudges.CategoryCheckIn)
	}

	// Delivered once to the bell (the insert) and once to push (accepted).
	if strings.Join(funnel.delivered, ",") != "missed_checkin/bell,missed_checkin/push" {
		t.Fatalf("funnel saw %v", funnel.delivered)
	}

	// The same draft again is a no-op everywhere: no second row, no second push.
	if _, created, err := svc.Raise(ctx, user, nudges.Draft{
		Kind: nudges.KindMissedCheckIn, DedupeKey: "2026-09-02", Title: "again",
	}); err != nil || created {
		t.Fatalf("duplicate raise: created=%v err=%v", created, err)
	}
	if len(pushes.sent) != 1 {
		t.Fatalf("duplicate raise pushed again: %d sends", len(pushes.sent))
	}
}

// A push the service tried but nobody accepted — no subscriptions, or the
// push service refused — must not be counted as delivered.
func TestRaiseDoesNotCountAPushNobodyReceived(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := seedUser(t, pool, "nudge-push-none@north.test")
	funnel := &funnelSpy{}
	svc := newStore(pool).WithClock(freeze(noon)).WithPush(&pushSpy{delivered: 0}).WithFunnel(funnel)

	if _, _, err := svc.Raise(ctx, user, nudges.Draft{
		Kind: nudges.KindGoalDeadline, DedupeKey: "g:1", Title: "Due", Href: "/app/goals/1",
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(funnel.delivered, ",") != "goal_deadline/bell" {
		t.Fatalf("funnel saw %v, want the bell only", funnel.delivered)
	}
}

// Coach replies and briefings already reached the person another way; they
// stay in the bell and are never pushed, exactly as they were never sent to
// Telegram.
func TestRaiseKeepsInAppOnlyKindsOutOfPush(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := seedUser(t, pool, "nudge-push-quiet@north.test")
	pushes := &pushSpy{delivered: 1}
	funnel := &funnelSpy{}
	svc := newStore(pool).WithClock(freeze(noon)).WithPush(pushes).WithFunnel(funnel)

	for _, kind := range []string{nudges.KindCoachReply, nudges.KindBriefingReady} {
		if _, _, err := svc.Raise(ctx, user, nudges.Draft{Kind: kind, DedupeKey: kind, Title: "t"}); err != nil {
			t.Fatal(err)
		}
	}
	if len(pushes.sent) != 0 {
		t.Fatalf("in-app kinds were pushed: %+v", pushes.sent)
	}
	if strings.Join(funnel.delivered, ",") != "coach_reply/bell,briefing_ready/bell" {
		t.Fatalf("funnel saw %v", funnel.delivered)
	}
}

func TestOpenMarksReadAndAttributesTheChannel(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := seedUser(t, pool, "nudge-open@north.test")
	funnel := &funnelSpy{}
	svc := newStore(pool).WithClock(freeze(noon)).WithFunnel(funnel)

	n, _, err := svc.Raise(ctx, user, nudges.Draft{
		Kind: nudges.KindWorkoutToday, DedupeKey: "2026-09-02", Title: "Leg day", Href: "/app/training",
	})
	if err != nil {
		t.Fatal(err)
	}

	opened, err := svc.Open(ctx, n.ID, user.ID, "push")
	if err != nil {
		t.Fatal(err)
	}
	if opened.ReadAt == nil {
		t.Fatal("open did not mark the nudge read")
	}
	if opened.Href != "/app/training" {
		t.Fatalf("open returned href %q", opened.Href)
	}
	if strings.Join(funnel.opened, ",") != "workout_today/push" {
		t.Fatalf("funnel saw %v", funnel.opened)
	}

	// Somebody else's nudge is not found, and the attempt is not counted.
	other := seedUser(t, pool, "nudge-open-other@north.test")
	if _, err := svc.Open(ctx, n.ID, other.ID, "push"); !apperr.Is(err, apperr.ErrNotFound) {
		t.Fatalf("open across accounts: %v, want not found", err)
	}
	if len(funnel.opened) != 1 {
		t.Fatalf("refused opens were counted: %v", funnel.opened)
	}
}

// The banner outlives the bell's row: checking in, or the next morning's ask,
// closes the note while it is still on the lock screen. Tapping it then is an
// open like any other, and leads to its page.
func TestOpenCountsANudgeAlreadyDismissed(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := seedUser(t, pool, "open-dismissed@north.test")
	funnel := &funnelSpy{}
	svc := newStore(pool).WithFunnel(funnel)

	n, _, err := svc.CreateIfAbsent(ctx, user.ID, nudges.Draft{
		Kind: nudges.KindDailyCheckIn, DedupeKey: "2026-09-02", Title: "t", Body: "b", Href: "/app/check-ins",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Dismiss(ctx, n.ID, user.ID); err != nil {
		t.Fatal(err)
	}

	opened, err := svc.Open(ctx, n.ID, user.ID, "push")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if opened.Href != "/app/check-ins" || strings.Join(funnel.opened, ",") != "daily_checkin/push" {
		t.Errorf("href = %q, opened = %v", opened.Href, funnel.opened)
	}
	if open, _ := svc.ListOpen(ctx, user.ID, 10); len(open) != 0 {
		t.Errorf("opening brought the note back to the bell: %#v", open)
	}

	other := seedUser(t, pool, "open-dismissed-other@north.test")
	if _, err := svc.Open(ctx, n.ID, other.ID, "push"); !apperr.Is(err, apperr.ErrNotFound) {
		t.Errorf("somebody else's nudge: err = %v, want not found", err)
	}
}

func TestOpenPathCarriesTheChannel(t *testing.T) {
	id := uuid.MustParse("11111111-2222-3333-4444-555555555555")
	got := nudges.OpenPath(id, "push")
	want := "/app/nudges/11111111-2222-3333-4444-555555555555/open?from=push"
	if got != want {
		t.Fatalf("OpenPath = %q, want %q", got, want)
	}
}

type fanoutSpy struct{ texts []string }

func (f *fanoutSpy) Notify(_ context.Context, _ uuid.UUID, text string) error {
	f.texts = append(f.texts, text)
	return nil
}

// A standing task's result reached nobody yet, so RaiseProactive sends the
// same coach_reply kind to Telegram and to browsers as well as the bell.
func TestRaiseProactiveFansACoachReplyOutEverywhere(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := seedUser(t, pool, "nudge-proactive@north.test")
	pushes := &pushSpy{delivered: 1}
	chat := &fanoutSpy{}
	funnel := &funnelSpy{}
	svc := newStore(pool).WithClock(freeze(noon)).WithPush(pushes).WithFanout(chat).WithFunnel(funnel)

	if err := svc.RaiseProactive(ctx, user, nudges.KindCoachReply, "msg-1",
		"Standing task · your sleep", "You slept 6h10.", "/app/chat/abc"); err != nil {
		t.Fatal(err)
	}
	if len(chat.texts) != 1 || !strings.Contains(chat.texts[0], "You slept 6h10.") {
		t.Errorf("telegram got %v", chat.texts)
	}
	if len(pushes.sent) != 1 {
		t.Errorf("push sent %d times, want 1", len(pushes.sent))
	}
	if strings.Join(funnel.delivered, ",") != "coach_reply/bell,coach_reply/push" {
		t.Errorf("funnel saw %v", funnel.delivered)
	}
}

// A standing task's push carries the /open link, and opening it lands on the
// thread the result was posted into.
func TestRaiseProactivePushOpensTheThread(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := seedUser(t, pool, "nudge-proactive-href@north.test")
	pushes := &pushSpy{delivered: 1}
	svc := newStore(pool).WithClock(freeze(noon)).WithPush(pushes)

	thread := "/app/chat/" + uuid.NewString()
	if err := svc.RaiseProactive(ctx, user, nudges.KindCoachReply, "msg-href",
		"Standing task", "Done.", thread); err != nil {
		t.Fatal(err)
	}
	assertPushOpens(t, ctx, svc, user.ID, pushes, thread)
}

// The daily briefing's body already went to Telegram, so NoteWithPush sends it
// to the bell and the lock screen but not to Telegram a second time, and the
// tap opens the chat it was posted into.
func TestNoteWithPushSendsABriefingToBrowsersButNotTelegram(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := seedUser(t, pool, "nudge-briefing-push@north.test")
	pushes := &pushSpy{delivered: 1}
	chat := &fanoutSpy{}
	funnel := &funnelSpy{}
	svc := prefsService(pool, noon).WithPush(pushes).WithFanout(chat).WithFunnel(funnel)

	thread := "/app/chat/" + uuid.NewString()
	if err := svc.NoteWithPush(ctx, user.ID, nudges.KindBriefingReady, "report-1",
		"Today's briefing", "Sleep more. Lift today.", thread); err != nil {
		t.Fatal(err)
	}
	if len(chat.texts) != 0 {
		t.Errorf("telegram got the briefing twice: %v", chat.texts)
	}
	if len(pushes.sent) != 1 || pushes.sent[0].title != "Today's briefing" {
		t.Fatalf("push sent %+v, want the briefing once", pushes.sent)
	}
	if strings.Join(funnel.delivered, ",") != "briefing_ready/bell,briefing_ready/push" {
		t.Errorf("funnel saw %v", funnel.delivered)
	}
	assertPushOpens(t, ctx, svc, user.ID, pushes, thread)

	// The same report again is a no-op: no second push.
	if err := svc.NoteWithPush(ctx, user.ID, nudges.KindBriefingReady, "report-1",
		"Today's briefing", "again", thread); err != nil {
		t.Fatal(err)
	}
	if len(pushes.sent) != 1 {
		t.Errorf("duplicate briefing pushed again: %d sends", len(pushes.sent))
	}
}

// Switching coach activity off silences the briefing push along with the bell.
func TestNoteWithPushRespectsTheSwitch(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := seedUser(t, pool, "nudge-briefing-off@north.test")
	savePrefs(t, pool, user.ID, notifications.Input{
		NudgeMissedCheckIn: true,
		NudgeGoalDeadline:  true,
		CoachActivity:      false,
		QuietStart:         "22:00",
		QuietEnd:           "07:00",
	})
	pushes := &pushSpy{delivered: 1}
	svc := prefsService(pool, noon).WithPush(pushes)

	if err := svc.NoteWithPush(ctx, user.ID, nudges.KindBriefingReady, "report-off",
		"Today's briefing", "x", "/app/chat/x"); err != nil {
		t.Fatal(err)
	}
	if len(pushes.sent) != 0 {
		t.Fatalf("switched-off briefing was pushed: %+v", pushes.sent)
	}
}

// Quiet hours hold the briefing push too.
func TestNoteWithPushRespectsQuietHours(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := seedUser(t, pool, "nudge-briefing-quiet@north.test")
	savePrefs(t, pool, user.ID, notifications.Input{
		NudgeMissedCheckIn: true,
		NudgeGoalDeadline:  true,
		CoachActivity:      true,
		QuietHoursEnabled:  true,
		QuietStart:         "22:00",
		QuietEnd:           "07:00",
	})
	pushes := &pushSpy{delivered: 1}
	// 06:00 UTC is inside the 22:00–07:00 window.
	svc := prefsService(pool, time.Date(2026, 9, 2, 6, 0, 0, 0, time.UTC)).WithPush(pushes)

	if err := svc.NoteWithPush(ctx, user.ID, nudges.KindBriefingReady, "report-quiet",
		"Today's briefing", "x", "/app/chat/x"); err != nil {
		t.Fatal(err)
	}
	if len(pushes.sent) != 0 {
		t.Fatalf("briefing was pushed in quiet hours: %+v", pushes.sent)
	}
}

// assertPushOpens checks the one push sent carries /open?from=push for its
// nudge, and that opening that nudge sends the person to want.
func assertPushOpens(t *testing.T, ctx context.Context, svc *nudges.Service, userID uuid.UUID, pushes *pushSpy, want string) {
	t.Helper()
	if len(pushes.sent) == 0 {
		t.Fatal("nothing was pushed")
	}
	href := pushes.sent[len(pushes.sent)-1].href
	prefix, suffix := "/app/nudges/", "/open?from=push"
	if !strings.HasPrefix(href, prefix) || !strings.HasSuffix(href, suffix) {
		t.Fatalf("push href = %q, want an attributed /open link", href)
	}
	id, err := uuid.Parse(strings.TrimSuffix(strings.TrimPrefix(href, prefix), suffix))
	if err != nil {
		t.Fatalf("push href %q has no nudge id: %v", href, err)
	}
	n, err := svc.Open(ctx, id, userID, "push")
	if err != nil {
		t.Fatal(err)
	}
	if n.Href != want {
		t.Fatalf("opening the push lands on %q, want %q", n.Href, want)
	}
}

type taggedFanoutSpy struct {
	fanoutSpy
	tagged   []taggedCall
	resolved []resolvedCall
}

type taggedCall struct {
	userID    uuid.UUID
	kind      string
	dedupeKey string
	text      string
}

type resolvedCall struct {
	userID     uuid.UUID
	kind       string
	dedupeKey  string
	updateText string
}

func (t *taggedFanoutSpy) NotifyTagged(_ context.Context, userID uuid.UUID, kind, dedupeKey string, text string) error {
	t.tagged = append(t.tagged, taggedCall{userID: userID, kind: kind, dedupeKey: dedupeKey, text: text})
	return nil
}

func (t *taggedFanoutSpy) ResolveTagged(_ context.Context, userID uuid.UUID, kind, dedupeKey, updatedText string) error {
	t.resolved = append(t.resolved, resolvedCall{userID: userID, kind: kind, dedupeKey: dedupeKey, updateText: updatedText})
	return nil
}

func completedText(_, body string) string {
	return "✅ Completed today's session: " + body
}

func TestResolveTodayEditsTheChatMessage(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := seedUser(t, pool, "nudge-dismiss-sync@north.test")
	chat := &taggedFanoutSpy{}
	svc := evalService(pool, noon).WithFanout(chat)

	_, created, err := svc.Raise(ctx, user, nudges.Draft{
		Kind:      nudges.KindWorkoutToday,
		DedupeKey: "2026-09-02",
		Title:     "Start today's session",
		Body:      "Upper A",
		Href:      "/app/training/1",
	})
	if err != nil || !created {
		t.Fatalf("raise workout nudge: created=%v err=%v", created, err)
	}
	if len(chat.tagged) != 1 || chat.tagged[0].dedupeKey != "2026-09-02" {
		t.Fatalf("tagged sends = %+v", chat.tagged)
	}

	if err = svc.ResolveToday(ctx, user.ID, nudges.KindWorkoutToday, completedText); err != nil {
		t.Fatal(err)
	}

	if len(chat.resolved) != 1 || chat.resolved[0].updateText != "✅ Completed today's session: Upper A" {
		t.Fatalf("resolved = %+v", chat.resolved)
	}
	open, err := svc.ListOpen(ctx, user.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 0 {
		t.Fatalf("still open: %+v", open)
	}
}

// The edit must not depend on the bell: somebody who swiped the note away
// and then trained still has a chat message asking them to train.
func TestResolveTodayEditsAMessageDismissedFromTheBell(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := seedUser(t, pool, "nudge-dismissed-first@north.test")
	chat := &taggedFanoutSpy{}
	svc := evalService(pool, noon).WithFanout(chat)

	n, _, err := svc.Raise(ctx, user, nudges.Draft{
		Kind: nudges.KindWorkoutToday, DedupeKey: "2026-09-02",
		Title: "Start today's session", Body: "Upper A",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Dismiss(ctx, n.ID, user.ID); err != nil {
		t.Fatal(err)
	}

	if err := svc.ResolveToday(ctx, user.ID, nudges.KindWorkoutToday, completedText); err != nil {
		t.Fatal(err)
	}
	if len(chat.resolved) != 1 {
		t.Fatalf("resolved %d messages, want 1", len(chat.resolved))
	}
}

// 23:30 in New York is already tomorrow in UTC. The nudge was keyed by the
// local date, so resolving by the server's date would miss it.
func TestResolveTodayUsesThePersonsDate(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := seedUserIn(t, pool, "nudge-west@north.test", "America/New_York")
	lateEvening := time.Date(2026, 9, 3, 3, 30, 0, 0, time.UTC) // 2026-09-02 23:30 EDT
	chat := &taggedFanoutSpy{}
	svc := evalService(pool, lateEvening).WithFanout(chat)

	if _, _, err := svc.CreateIfAbsent(ctx, user.ID, nudges.Draft{
		Kind: nudges.KindWorkoutToday, DedupeKey: "2026-09-02",
		Title: "Start today's session", Body: "Upper A",
	}); err != nil {
		t.Fatal(err)
	}

	if err := svc.ResolveToday(ctx, user.ID, nudges.KindWorkoutToday, completedText); err != nil {
		t.Fatal(err)
	}
	if len(chat.resolved) != 1 || chat.resolved[0].dedupeKey != "2026-09-02" {
		t.Fatalf("resolved = %+v", chat.resolved)
	}
}

// Meal reminders are keyed "<day>:<reminder>", several a day. Resolving the
// day closes each of them and leaves other days alone.
func TestResolveTodayCoversKeysScopedToTheDay(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := seedUser(t, pool, "nudge-scoped@north.test")
	chat := &taggedFanoutSpy{}
	svc := evalService(pool, noon).WithFanout(chat)

	for _, key := range []string{"2026-09-02:breakfast", "2026-09-02:lunch", "2026-09-01:lunch"} {
		if _, _, err := svc.CreateIfAbsent(ctx, user.ID, nudges.Draft{
			Kind: nudges.KindMealReminder, DedupeKey: key, Title: "log " + key,
		}); err != nil {
			t.Fatal(err)
		}
	}

	if err := svc.ResolveToday(ctx, user.ID, nudges.KindMealReminder, func(title, _ string) string { return "✅ " + title }); err != nil {
		t.Fatal(err)
	}
	if len(chat.resolved) != 2 {
		t.Fatalf("resolved %d, want today's 2: %+v", len(chat.resolved), chat.resolved)
	}
	open, err := svc.ListOpen(ctx, user.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 1 || open[0].DedupeKey != "2026-09-01:lunch" {
		t.Fatalf("open = %+v, want only yesterday's", open)
	}
}

// stubTraining stands in for internal/workouts: today is a plan day, and
// done says whether a session has finished it.
type stubTraining struct{ done bool }

func (s *stubTraining) DueToday(context.Context, users.User, time.Time) (string, string, bool, error) {
	return "Upper A", "/app/fitness", true, nil
}

func (s *stubTraining) RestToday(context.Context, users.User, time.Time) (bool, error) {
	return false, nil
}

func (s *stubTraining) CompletedToday(context.Context, users.User, time.Time) (bool, string, error) {
	return s.done, "Upper A", nil
}

// A walk on a plan day reaches the coordinator as a finished activity too.
// Only a session that finishes the plan day may mark the reminder done.
func TestResolveTodayLeavesTheWorkoutOpenUntilThePlanDayIsDone(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	user := seedUser(t, pool, "nudge-walk@north.test")
	chat := &taggedFanoutSpy{}
	training := &stubTraining{}
	svc := evalService(pool, noon).WithFanout(chat).WithTraining(training)

	if _, _, err := svc.Raise(ctx, user, nudges.Draft{
		Kind: nudges.KindWorkoutToday, DedupeKey: "2026-09-02",
		Title: "Start today's session", Body: "Upper A",
	}); err != nil {
		t.Fatal(err)
	}

	if err := svc.ResolveToday(ctx, user.ID, nudges.KindWorkoutToday, completedText); err != nil {
		t.Fatal(err)
	}
	if len(chat.resolved) != 0 {
		t.Fatalf("resolved after a walk: %+v", chat.resolved)
	}

	training.done = true
	if err := svc.ResolveToday(ctx, user.ID, nudges.KindWorkoutToday, completedText); err != nil {
		t.Fatal(err)
	}
	if len(chat.resolved) != 1 {
		t.Fatalf("resolved %d after the plan day was done, want 1", len(chat.resolved))
	}
}
