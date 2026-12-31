# Advanced gamification — the full playbook, for a later phase

Written 2026-09-02, alongside the two mechanics that *were* built that day:
the streak-at-risk nudge (`internal/nudges`, kind `streak_at_risk`) and the
moments cards (`internal/moments`, rendered by `web/shared/moment`). This is a
decision record and a starting point, not a build order. **Nothing here is
implemented.**

It exists because the recommendation of the day was "moments and risk, not an
economy", and a recommendation to defer should leave the deferred thing
designed rather than forgotten. When the gate below opens, start here.

---

## The gate

Do not start any section below until all three are true:

| Number | Read from | Threshold |
|---|---|---|
| Streak-at-risk works | `nudge_opened{kind:streak_at_risk}` within the same local day as `nudge_delivered`, vs the same for `daily_checkin` | Evening warning is opened materially more often than the morning reminder, and the person checks in that day |
| Moments work | week-4 retention of accounts that hit `moment_shown{kind:streak}` at day 3 vs accounts that reached a 3-day streak before moments existed | The cohort with the card retains better |
| There are people | strangers-count from the demand-hour scoreboard | Above the operating rule's threshold (ten), so an A/B has two arms with somebody in each |

If the first two are flat, people are not moved by loss or recognition in this
product, and an economy built on both will be flat too. If the third is not
met, an economy is balanced against nobody.

---

## What survives from the lean version

Three principles were the reason not to build this yet. They do not go away
when it is built; they are its constraints.

1. **Reward outcomes the coach can verify, never the act of logging.** A kept
   habit on its scheduled day, a milestone closed, a training session that
   arrived from Strava, a form check completed. Not "opened the app", not
   "sent a message", not "saved a check-in" — a check-in is how the coach
   learns, and paying for it teaches people to type anything.
2. **Nothing is purchasable.** No freezes, no boosts, no cosmetics for money.
   The moment a mechanic can be bought, the honest signal it was measuring is
   gone. Pro is a tier of capability, not of points.
3. **The `helpful` column stays outside the economy.** It is the one label a
   learned user model cannot derive from behaviour
   (`migrations/20260828180000_feedback_signals.sql`). Rewarding a rating, in
   either direction, poisons it.

And one from `DOMAIN.md`: a ledger is a **log** — append-only, never
"due", aggregated on read. Totals and levels are derived, never stored.

---

## The mechanics

Each section names Duolingo's version, North's version, and the reason for the
difference.

### XP

*Duolingo:* every lesson pays 10–15 XP, bonuses for combos and speed, doubled
in "XP boost" windows.

*North:* a fixed table of verified actions, each paying once per local day per
reference, with diminishing returns on volume so ten water logs are not ten
rewards.

| Action | Verified by | XP | Cap |
|---|---|---|---|
| Habit kept on a scheduled day | `habits.Complete` on a day the schedule names | 10 | one per habit per day |
| Check-in streak day (3+) | `checkins.StreakAt` crossing into a new day | 5 | one per day |
| Training session logged | `activity_sessions` row from Strava sync or the in-app timer, ≥ 10 min | 20 | two per day |
| Form check completed | `media` analysis ready | 15 | one per day |
| Milestone completed | `goals.SetMilestoneStatus` → completed | 40 | per milestone, once |
| Goal achieved | `goals.SetStatus` → achieved | 150 | per goal, once |
| Weekly review read | `reports` opened within 48h of ready | 10 | per report |

Not on the table, deliberately: sending a message, opening the app, reading a
nudge, rating anything, uploading a document, connecting a source (that is the
funnel's job, and the reward for connecting a source is the coach getting
better).

Reversals: a habit un-completed, a milestone reopened, a goal moved back to
active writes a **negative** ledger entry of the same amount with the same
`ref_id`. The ledger stays append-only; the total stays honest.

### Levels

*Duolingo:* levels unlock nothing but a number; leagues are the real ladder.

*North:* levels are **titles** derived from lifetime XP, with no unlocks and
no losses. Seven of them, named for the domain rather than numbered, spaced
so the first two arrive in the first month and the last takes about a year of
real adherence. The coach knows the title through the context builder and can
use it in a sentence; the dashboard shows it under the mascot.

Nothing is gated by level. A gate would make the level a currency.

### Daily goal

*Duolingo:* choose 10/20/30/50 XP per day; the ring fills; the streak counts
days the ring closed.

*North:* one target per day, chosen from what the person actually has —
"check in", "keep every scheduled habit", "one training session" — or the XP
equivalent (15/30/50). Set on the notifications preferences row
(`daily_goal_kind`, `daily_goal_xp`), changed in settings, defaulting to
"check in" because that is the streak the app already keeps.

The ring is the dashboard's `today` panel. It replaces nothing; it sits above
the KPI strip.

**The check-in streak does not become the daily-goal streak.** They are two
numbers. Merging them would turn "I checked in" into "I earned enough", which
is the first step toward paying for logging.

### Streak freeze (rest day)

*Duolingo:* buy a freeze with gems; it auto-applies on a missed day.

*North:* a **rest day** is earned, never bought — one per seven consecutive
check-in days, held to a maximum of two, auto-applied on the first missed
day, and named honestly: the streak line reads "12 days (1 rest day)" rather
than pretending the day happened. `checkins.StreakAt` gains a `rests
[]time.Time` input read from a `streak_rests` log.

A rest day is not a failure and the copy must never say otherwise. The
streak-at-risk nudge is **suppressed** when a rest day is available: a person
with a freeze in hand does not need to be scared into the app at 19:00.

### Badges

*Duolingo:* dozens, tiered, with monthly challenge badges.

*North:* a **small fixed set**, each tied to something the domain already
records, each earned once, none tiered. First cut, no more than twelve:

| Badge | Earned on |
|---|---|
| First week | 7-day check-in streak |
| First month | 30-day check-in streak |
| Hundred | 100-day check-in streak |
| On time | a goal achieved on or before its target date |
| Checkpoint | first milestone completed |
| Under the bar | first form check completed |
| Consistent | a habit kept 4 weeks without a miss on its schedule |
| Connected | Strava or Apple Health delivering for 30 days |
| Reviewed | 8 weekly reviews read |
| Honest | 20 `helpful` ratings given — *earned for answering, not for the answer* |

The last one is the only place the `helpful` column touches the economy, and
it pays the same for yes and no, which is the whole point of it.

Badges render on a "progress" page under insights and nowhere else. No badge
appears in a nudge, a push, or the coach's replies unless the person brings
it up.

### Leagues, friends, leaderboards — deferred, with reasons

*Duolingo:* weekly leagues of 30 strangers, promotion and demotion, the single
strongest retention lever they have published.

*North:* not built, for three reasons that will still be true when the rest
of this document is built:

- **Single-player by design.** Nothing in the product is visible to another
  account, and the memory the coach holds is the most private data most
  people will ever type into software. A leaderboard is the first surface
  where one person's data reaches another's screen.
- **Cohort size.** A league needs tens of active accounts per bracket per
  week. Below that it is a room of one, which is worse than no room.
- **What it would reward.** XP volume, which under the table above means
  training and habits — good — but also means the person with three habits
  outranks the person with one, which says nothing about either of them.

The door left open: a **self-league** — this week vs your last four — is a
leaderboard with one name on it and no privacy cost. If the numbers say
people want a ladder, build that one first.

**Update, 2026-09-30 — friends, not leagues.** The product owner decided
Khepri should have Strava-style friends: follows, invite links, and later
achievements others can see and small groups ("crews") that keep each other
accountable. That supersedes "single-player by design" above, and it is
built so the first reason still holds:

- **Consent both ways.** A follow waits for the other person's yes
  (`internal/social`). Blocks hide each from the other completely.
- **Nothing is visible by default.** A follow alone shows a name and a handle.
  What a follower may see is chosen category by category (training, streaks,
  goal progress) and never includes the journal, decisions, memories,
  nutrition detail or raw health numbers.
- **Still no leagues.** The cohort-size and what-it-rewards reasons stand:
  kudos and crews, not rankings.

**Update, 2026-10-02 — XP, levels and a friends leaderboard.** The product
owner asked for Norviq's leaderboards and gamification. Built in
`internal/xp`, narrower than the sections below describe:

- **XP is derived, not a ledger.** Every row in the XP table above already
  lives in its own slice, so one query counts them on read (workouts, habits
  kept on their days, streak days from day 3, milestones, goals). No hooks, no
  reversals, nothing stored. Form checks and weekly reviews are not counted
  yet. Because it is derived it is retroactive, which the rollout section
  below argued against; with fewer than ten strangers there is no cohort to
  protect.
- **Levels** are the seven titles, from lifetime XP, unlocking nothing.
- **Friends-only leaderboard**, never strangers: the viewer plus accepted
  follows who share that category, minus blocks. XP needs a fourth sharing
  switch, `xp`, off by default. Still no leagues, promotion or demotion.
- **Not built:** daily goal ring, rest days, badges, the per-account switch
  and cohort rollout, analytics events.

**Update, 2026-10-08 — effort that was not paying.** A gap review against
Norviq found three kinds of real effort that earned nothing. All three are
still derived on read, and none adds a table:

| Kind | Counted from | XP | Cap |
|---|---|---|---|
| `week_reviewed` | `weekly_focus.reviewed_at` | 25 | one per planned week; the server picks the week, so old weeks cannot be filed to farm it |
| `streak_mark` | the check-in run reaching 7, 30, 100 or 365 days (`achievements.StreakMarks`) | 50 | once per mark per run; a run that breaks and comes back pays again, because the days were done again |
| `challenge_met` | `achievements` rows of kind `crew_challenge_met` | 30 | one per crew per week |

A crew's challenge used to repeat with no result. `crews.ChallengeSweeper`
now closes each crew's week on the member's Monday morning (07:00–09:00 local,
the same window as area streaks) and records `crew_challenge_met` for each
member who reached the target. A challenge set after the week ended does not
count for it. The moment is filed under what it counted: check-ins under
streaks, workouts under training, so it is shared only by those switches.

`GET /xp` keeps `week[]` to the first five kinds, because shipped iOS builds
decode its `kind` as a closed enum and a new value would fail the whole
response. Every kind is in `earned[]`, whose `kind` is open-ended.

Still not copied from Norviq: ranking by portfolio return (a wealth metric),
and XP for pressing a check-in button.

**Update, 2026-10-27 — the gate is overridden; check-ins that reward.** The
product owner asked for check-ins people want to come back to, and chose to
ship before the gate's three numbers were read: to everyone, with no
per-account switch and no cohort rollout. The events below still say whether
it worked; nothing turns it off but a revert. Built:

- **Rest days, derived rather than logged.** `checkin.ComputeRun` walks the
  check-in days forward: one rest earned per seven check-in days in a run,
  at most two held, spent on a fully missed day. A rest bridges the day
  without counting it ("12-day streak · 1 rest day used"). There is no
  `streak_rests` table: the run is a pure function of the dates, like every
  other total here. `checkin.RestsFrom` (ship day) is the one concession to
  "no retroactive awards": rests may be *earned* from older days but only
  *spent* on gaps from that day on, so nobody's history jumps overnight and
  the marks in between are not skipped. `StreakAt` reads the run, so the
  nudges, achievements, crews and the friends leaderboard agree with the page.
- **XP stays strict.** `internal/xp`'s SQL streak does not see rest days: a
  rest is not effort and pays nothing. Insights' consistency streaks are a
  different count and are unchanged.
- **Moments for a check-in**, `moments.ForCheckIn`, one per *creating* save,
  rarest first: a streak mark, a full Monday–Sunday week, a rest day earned,
  and a comeback ("New run. Your best is N days.") on the first day of a run
  after one of three or more. Edits never fire a card. The app gets them in
  the save response, and both surfaces record `moment_shown`.
- **The week** is on the check-ins API and the saved panel. A past day with
  neither a check-in nor a rest is `none`, never "missed".
- **The coach's note** (`internal/checkinreply`): one fast-model call writes
  at most two sentences about what the person actually wrote, stored per
  check-in content. It is the reward that does not pay for logging, because it
  is only as good as what was written. On the 7th, 14th and 30th check-in Go
  finds the clearest pattern and the model only phrases it. No XP or streak
  talk, no guilt, no medical advice, a crisis line. Any failure is no note.
- **A daily reminder** (`daily_checkin`), gain-framed, on by default under the
  existing switch, now labelled "Check-in reminders". It goes out at 06:00 in
  the person's own time zone, or when their quiet hours end, and never after
  noon, on any day without a check-in, training day or not. On a day the plan
  leaves free it asks about the rest ("Rest day. How did you recover?")
  instead of counting the run: with no session to bring them, that is the day
  people forget the app. Silence slows it down: each of the first seven days,
  then day 14, then weekly, when it says how long it has been. Since
  2026-12-30; it took over from the reminder at a learned hour (`usual_time`)
  and the note after a silence (`missed_checkin`).
- **Nothing at midnight.** A note that is due on a day rather than at a time
  (photo, progress check, goal deadline, the older first-week notes) waits for
  06:00 local as well. Times the person chose are kept to the minute:
  medication, meals, their evening hour.
- **One evening ask.** `streak_at_risk`, `crew_checkin` and the evening
  reflection share **one slot**, separate from the morning's, so nobody is
  asked for the same check-in more than twice a day.
- **`streak_at_risk` is held to 18:00–21:00.** It had no upper hour and so
  broke this document's own "no loss-framed copy after 21:00". It is also
  suppressed while a rest day is held, as designed above.
- **Two-tap check-ins** from the widget and a notification's buttons record
  sources `widget` and `notification`, so those surfaces can be measured.

Still not built: badges as designed here (the awards in `internal/awards`
are their own thing), the daily goal ring, the per-account switch and the
`xp_earned`/`rest_day_used` events. The anti-patterns below all still hold.

**Update, 2026-10-21 — open follow and awards.** The product owner asked for
Strava-style following and Apple Fitness-style awards. The full design is
`docs/superpowers/specs/2026-10-21-follow-awards-design.md`; what it changes
here:

- **Follows no longer wait for a yes.** A follow is instant, like a public
  Strava profile. Blocks still hide each from the other completely, and a
  person can remove any follower.
- **Followers see awards and workouts.** Every workout becomes a feed card
  (time, sets, volume, top lifts, PRs). Body numbers, meals, sleep figures,
  medications, mood and the journal stay private.
- **Badges, wider than the list above.** About 34, across every area of the
  app instead of at most twelve. Each is still earned once, never tiered, and
  never sent as a push. Badges from sleep, nutrition, fasting, the journal
  and body data stay on their owner's profile and never reach a follower.
- **History counts, awarded on the next event.** Nothing is backfilled at
  deploy. A person who already has 57 workouts earns First, 10 and 50
  together when they log the next one.
- **A monthly challenge** with a limited-edition medal, its target set from
  the person's own last three months. A missed month is never mentioned.
- **Awards share by default.** A fifth sharing switch, `awards`, is on for
  everyone, existing accounts included.

---

## Schema sketch

Proposed, not existing. Names follow `DOMAIN.md`'s log shape.

```sql
-- Append-only. Totals are SUM(amount); never stored.
CREATE TABLE xp_ledger (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind       text        NOT NULL,            -- table row above, e.g. 'habit_kept'
    amount     int         NOT NULL,            -- negative on reversal
    ref_id     uuid,                            -- the habit, session, milestone, goal, report
    local_date date        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX xp_ledger_user_date_idx ON xp_ledger (user_id, local_date DESC);
-- One award per (user, kind, ref, day). The cap column of the table above
-- is enforced here for the once-per-day kinds and in Go for the "two per day" one.
CREATE UNIQUE INDEX xp_ledger_once_idx ON xp_ledger (user_id, kind, ref_id, local_date)
    WHERE amount > 0;

CREATE TABLE user_badges (
    user_id    uuid        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    badge      text        NOT NULL,            -- fixed set in Go, not a table
    earned_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, badge)
);

-- Rest days are a log too: one row per day one was spent.
CREATE TABLE streak_rests (
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    local_date date NOT NULL,
    PRIMARY KEY (user_id, local_date)
);

ALTER TABLE notification_preferences
    ADD COLUMN daily_goal_kind text NOT NULL DEFAULT 'checkin',
    ADD COLUMN daily_goal_xp   int  NOT NULL DEFAULT 15;
```

Badges are a Go constant set, not a table, for the same reason nudge kinds
are strings: adding one should be a line of Go, not a migration. Levels are a
Go table of thresholds. Neither has a row anywhere.

---

## Where it plugs in

`internal/moments` is the seam. Today it answers "is this worth a card". Then
it also answers "is this worth a ledger entry", and the two handlers that call
it already have the funnel wired:

| Hook | Today | Then |
|---|---|---|
| `internal/checkins/handler.go` `momentFor` | `moments.ForStreak` | plus `ledger.Award(streak_day)` when the streak advanced |
| `internal/goals/handler.go` `momentFrom` | `ForGoalAchieved`, `ForMilestoneCompleted` | plus the goal and milestone awards; reversals in `setStatus` when leaving achieved |
| `internal/habits/service.go` `Complete` / `Uncomplete` | nothing | award / reverse `habit_kept` when today is a scheduled day |
| `internal/fitness/strava/sweep.go`, `internal/activity` | nothing | `session_logged` on a new session ≥ 10 min |
| `internal/media` `WithOnReady` | raises `form_ready` nudge | plus `form_check` award |
| `internal/reports` open | nothing | `review_read` within 48h |
| `internal/nudges/service.go` `evalStreakAtRisk` | fires at 18:00 | suppressed while a rest day is held |
| `internal/checkins/service.go` `StreakAt` | consecutive days, 1-day grace | plus rest days from `streak_rests` |
| `internal/coach` context builder | streak via `get_check_in_streak` | plus level title and this week's XP, one line |
| `internal/ai/prompts/weekly_review.md` | "quote their wins" | plus the week's XP and any badge earned, and *only* if the person has the feature on |

A new slice, `internal/ledger`, owns `xp_ledger`, `user_badges`,
`streak_rests`, the award/reverse API, the level table, and the badge rules.
It is called by the slices above and imports none of them; it knows kinds and
amounts, not habits or goals.

---

## Surfaces

- **Dashboard**: the daily ring above the KPI strip; level title under the
  mascot; nothing else. The dashboard is already full.
- **Progress page** (`/app/insights/progress`, exists as a tab): this week's
  XP by kind, the level and what is next, the badge grid, the rest days held.
  This is the only place badges render.
- **Settings → Notifications**: the daily goal picker, and the master switch
  (below).
- **Telegram**: `/streak` and `/week` replies, text only.
- **Mascot**: `celebrate` on a level or a badge, through the same
  `web/shared/moment` card that streaks and goals use today.
- **Nudges**: none. No "you are 5 XP from your daily goal". The streak-at-risk
  nudge is the only loss-framed message the product sends, and it stays about
  the check-in.

---

## Events

Same funnel, same `capture` path in `internal/analytics/funnel.go`:

| Event | Properties | Question it answers |
|---|---|---|
| `xp_earned` | `kind`, `amount` | Which verified actions the economy actually pays for in practice |
| `level_reached` | `level` | Time-to-level as a retention proxy |
| `badge_earned` | `badge` | Whether any badge is reached by more than a handful of people |
| `rest_day_used` | — | Whether freezes save streaks or merely delay the end |
| `daily_goal_met` | `kind` | Whether the ring closes, and how often |

The read: week-4 and week-12 retention, economy-on vs economy-off cohorts.
If the gap is inside noise after eight weeks, the switch stays off and this
document gets a "superseded" note like `docs/byok-plan.md` has.

---

## Rollout

- **Per-account switch**, `users.gamification_enabled`, set by a `main
  gamify <email> on|off` subcommand in the style of `main tier`. Off by
  default. The ledger writes regardless; only rendering is gated, so the
  cohort comparison has the same data on both sides.
- **Cohort by signup week**: alternate weeks on and off for eight weeks, then
  read the events above.
- **Kill switch**: `GAMIFICATION_ENABLED=false` in the environment hides every
  surface for everyone and keeps writing the ledger, so turning it back on
  loses nothing.
- **No retroactive awards.** The ledger starts the day it ships. Backfilling
  three months of habits as XP would hand long-time users a level on day one
  and tell them nothing.

---

## Anti-patterns to refuse

Each of these was a design pressure at some point while writing this, and
each is a way the mechanics above become the thing they were built not to be.

- Buying anything: freezes, boosts, badges, cosmetics.
- XP for opening the app, reading a nudge, sending a message, or rating.
- Loss-framed copy after 21:00 local, or on a rest day, or in a push.
- A badge in a nudge. A badge in the coach's mouth unprompted.
- Merging the check-in streak into the daily-goal streak.
- Storing a total or a level.
- Retroactive awards.
- A leaderboard of strangers, or one that ranks money, body numbers or
  anything but effort. (Since 2026-10-02 friends who opt in are ranked by XP,
  streaks and workouts; see the updates under "Leagues, friends,
  leaderboards".)
- Any mechanic that makes a missed rest day, a paused goal, or an abandoned
  goal read as a failure. The product exists for month eight; people who get
  there have paused and abandoned things.
