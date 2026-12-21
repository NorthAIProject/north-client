# DOMAIN.md

> This document describes North's **domain model**: what the product tracks about a
> person's life, how those concepts differ from each other, and where each one lives
> in the code.
>
> `ARCHITECTURE.md` explains how the system is built. This explains what it is about.
>
> Intended for both human contributors and AI coding agents.

---

# Why this document exists

North began as a training app. For a while, "what does the product know about you"
was answerable by reading `internal/workouts`.

It is not anymore. A Personal Growth OS coaches across the whole of someone's life,
which means a growing number of slices each own a piece of the picture, and the
interesting behaviour — the coach noticing that bad sleep is what actually broke
this week's training — lives in how those pieces combine rather than in any one of
them.

This document is the map of those pieces. Read it before adding a new one.

---

# The three shapes

Nearly everything North tracks is one of three things. Getting this distinction
right is the difference between a coherent model and a pile of tables, because each
shape has a different lifecycle, a different storage pattern, and a different way of
being summarised for the coach.

## 1. Logs — things that happened

A log is a **record of an event, at a point in time**. It is never "due", it cannot
be missed, and it is not right or wrong. It only accumulates.

| Log | Slice | Table |
|---|---|---|
| A tracked bout of exercise | `internal/activity` | `activity_sessions` |
| Something eaten | `internal/meals` | `food_logs` |
| Water drunk | `internal/hydration` | `hydration_logs` |
| A night's sleep | `internal/sleep` | `sleep_logs` |
| A daily reflection | `internal/checkins` | `check_ins` |
| A journal entry | `internal/mind` | `journal_entries` |
| A recorded decision | `internal/decisions` | `decisions` |
| A body measurement | `internal/biometrics` | `user_biometrics` |
| Caffeine drunk | `internal/caffeine` | `caffeine_logs` |
| Sets lifted (weight and reps), and the records and estimated maxes read from them | `internal/lifts` | `set_logs` |
| A fasting window | `internal/fasting` | `fasting_sessions` |
| A supplement taken | `internal/supplements` | `supplement_logs` |
| A day's screen time | `internal/screentime` | `screen_time_logs` |
| Where it is sore today | `internal/soreness` | `soreness_logs` |
| A form-check video analysis | `internal/media` | `form_analyses` |

A decision is not a journal entry. The journal is how someone felt; a decision is what they chose, which options they turned down, and (later) what happened. They share the append-per-event storage flavour and nothing else.

Logs come in two storage flavours, and which one to use is decided by **how often a
person records it**:

- **Append-per-event** — several entries per day, aggregated on read. Water and
  food work this way: you drink a glass at a time. Pattern: a `log_date` column and
  a `(user_id, log_date DESC)` index. Reference: `migrations/00016_create_food_logs.sql`.
- **Upsert-per-day** — at most one per local day, edited in place. Sleep and
  check-ins work this way: you did not have two nights last night. Pattern:
  `UNIQUE (user_id, local_date)`. Reference: `migrations/00009_create_check_ins.sql`.

Both compute `local_date` in the **user's** timezone at write time, so "today"
means their today rather than UTC's.

## 2. Habits — things that should keep happening

A habit is a **recurring intention with a schedule**. Unlike a log it *can* be
missed, which is the entire point: adherence and streaks are only meaningful
against an expectation.

| Concept | Slice | Table |
|---|---|---|
| A recurring behaviour + its completions | `internal/habits` | `habits`, `habit_completions` |
| A meal reminder | `internal/meals` | `meal_reminders` |

Schedules are stored as `days_of_week smallint[]` matching Go's `time.Weekday`
(0 = Sunday). Per-day idempotency is enforced by a uniqueness constraint —
`UNIQUE (habit_id, local_date)` for completions, `last_fired_local_date` for
reminders.

**Streaks are schedule-aware.** A habit scheduled for Mondays, Wednesdays and
Fridays must not break its streak on a Tuesday. This is the one place in the model
where the obvious implementation is wrong, and it is why `habits` computes streaks
itself rather than reusing the simpler consecutive-days logic in
`internal/checkins`.

## 3. Objectives — things being aimed at

An objective is a **standing target or intention**. It is not an event and has no
schedule; it is the thing logs and habits are measured against.

| Objective | Slice | Table |
|---|---|---|
| A stated goal, in the user's words | `internal/goals` | `goals`, `goal_updates`, `goal_milestones` |
| Calorie and macro targets | `internal/calculator` | `user_macro_plans` |
| Diet preferences (vegan, low-carb…) | `internal/meals` | `user_diet_preferences` |
| Standing settings (units, default goal) | `internal/preferences` | `user_preferences` |
| A generated training plan | `internal/workouts` | `workout_plans` |
| The shape of a day (kitchen closes, no caffeine after, screens off) | `internal/day` | `day_rules` |
| "Months since" (dentist, haircut) | `internal/milestones` | `milestone_trackers` |
| A weight to aim at | `internal/preferences` | `user_preferences.target_weight_kg` |

## Where imported data fits

A log does not have to be typed by a person. `internal/fitness/strava` imports
recorded activities into the same `activity_sessions` table that in-app tracking
writes to, marked `source='strava'` with the provider's id in `external_id`.

Two rules keep that honest:

- **Imports are logs like any other.** They are not a parallel table, a separate
  history, or a different type. A run is a run whether a watch recorded it or a
  person tapped start.
- **Dedupe belongs in the schema.** `UNIQUE (source, external_id)` plus
  `ON CONFLICT DO NOTHING` is what lets a sync run as often as it likes without
  anyone reasoning about it. A provider integration that had to remember what it
  had already imported would eventually get it wrong.

Provider integrations live under `internal/fitness`, which its package doc
claims for exactly this. They are **not** sign-in: disconnecting a provider must
never affect someone's ability to log in, which is why Strava has its own table
rather than a row in `auth_identities`.

## Finding friends

`internal/social` owns how accounts find each other, and every way in is
opt-in through a handle: no handle, not findable.

- **Contacts** match by hash only (`POST /friends/match`): SHA-256 of
  lower-cased emails and of E.164 phone numbers. Nothing is stored.
- **Phone numbers** live on `users` (`phone_e164`, `phone_verified_at`), set
  only after a texted code (`internal/social/phone`, Twilio Verify behind a
  `Verifier` interface). Unique: the latest account to prove a number takes
  it. `phone_verifications` is both the pending code and the SMS rate limit.
- **Facebook** is a link, not a sign-in. It is an `auth_identities` row with
  provider `facebook`, which bends the Strava rule above on purpose: there is
  no Facebook sign-in, so the row can never be how somebody logs in, and
  removing it can never lock anybody out. The token is used once, in the
  callback, and dropped; `facebook_imports` keeps the Khepri accounts found
  for an hour so the page and the app can show them.

## Device metrics and My Day

`internal/health` stores whatever a phone or bridge app sends as
`health_metrics` rows — no migration per metric. My Day (`internal/day`) reads
these names; they are the contract with the iOS sync:

| Metric | Unit | Shape |
|---|---|---|
| `sleep_deep`, `sleep_rem`, `sleep_core`, `sleep_awake` | min | one row per block, start/end are the block's |
| `active_calories`, `exercise_minutes`, `stand_hours`, `time_in_daylight` | kcal / min / count / min | one row per day |
| `dietary_water`, `dietary_energy`, `dietary_protein`, `dietary_carbs`, `dietary_fat` | ml / kcal / g | one row per day |
| `body_mass` | kg | one row per measurement |
| `bp_systolic`, `bp_diastolic` | mmHg | one row each per reading; typed-in readings use source `manual` |
| `dietary_vitamin_a`, `dietary_vitamin_c`, `dietary_vitamin_d` | µg / mg | one row per day; any amount counts toward nutrient coverage |
| `screen_minutes` | min | one row per day, from a Shortcut; a `screen_time_logs` row wins |

Dietary rows are only what *other* apps logged: the phone never uploads samples
this app wrote itself, so My Day adds them to North's own logs without counting
anything twice.

`internal/day` owns no log. It composes one local date across the slices above,
the same way the dashboard composes a range, and owns only `day_rules`.

`internal/stats` owns nothing at all. It reads sleep, cardio, food, caffeine,
screen time, check-ins and lifted sets over a window, and says what they add
up to and which of them move together (the insights Sleep, Cardio and
Patterns pages, the eating section of Nutrition, and `/api/v1/stats/*`).

---

# Life domains

Cutting across all three shapes is the question of **which part of a life** something
belongs to. That vocabulary lives in exactly one place:

**`internal/shared/lifedomain`** — `fitness`, `health`, `work`, `learning`,
`personal`, `other`.

It is a plain Go list with no dependencies, following the same pattern as
`memory.Categories` (`internal/memories/memory/memory.go`): one list, consumed by
UI selects, write-side validation, and AI enum schemas alike. Columns holding a
domain are plain `text` with **no CHECK constraint** — validation is Go-side, so
adding a domain is a code change and never a migration.

`goal.Categories` is an alias of this list. Habits use it directly.

Note what this vocabulary is **not**:

- It is **not** the package layout. `internal/meals` and `internal/activity` are
  both "fitness"; `internal/mind` spans health and personal.
- It is **not** the navigation. `layout.BuildNav` groups by where a user expects to
  click (Fitness / Mind / Care), which is a UX question, not a modelling one.
- It is **not** `memory.Categories`, which classifies *kinds of fact*
  (`injury`, `equipment`, `schedule`) rather than areas of life. A memory could
  reasonably carry both one day; they are orthogonal.

Keeping these separate is deliberate. They answer different questions and they
change for different reasons.

---

# Scheduled nudges

Accountability that does not wait for the person to open chat lives in
`internal/nudges`. A worker job evaluates deterministic rules (missed check-in,
approaching goal deadline) in the user's timezone and writes `user_nudges`
rows. The web process only lists, marks read, and dismisses. The coach model
does not produce these notes and they do not go into the context block.

---

# Reflection sessions

A reflection is a `conversations.kind`, not a new slice and not a second coach.
`CoachService` runs it with `PromptBuilder.Reflection`: three to five questions,
then a written summary stored on the conversation row. Optional "save to memory"
is the existing pending/approve path, scoped to that thread. It is not a daily
check-in and not a journal entry.

---

# How the coach sees all of this

Everything above is only worth storing because it reaches the coach. That happens
through exactly one interface, in `internal/coach/context_builder.go`:

```go
type ContextSource interface {
    Name() string
    Collect(ctx context.Context, req ContextRequest, into *Context) error
}
```

A slice contributes by writing a `context_source.go` and being registered in the
`coach.NewContextBuilder(...)` varargs in `cmd/api/main.go`. Rules worth knowing
before writing one:

- **Sources hand over prose, never structures.** Each domain type carries a
  `Summary() string`; the coach receives rendered text. This is what keeps the
  prompt readable in a log when someone is working out why the coach said what it
  said.
- **A failing source degrades the reply rather than failing it.** A coach that
  cannot reach the goals table should still answer, having correctly said it cannot
  see the user's goals.
- **Empty sections are labelled, not omitted.** "Hydration: nothing logged yet"
  tells the model there is nothing; silence invites it to invent something.
- **Several sources may share one heading.** `FitnessSummary` is written by both
  `calculator` and `activity`; `DailySignals` by both `sleep` and `hydration`. One
  field per slice would make the prompt a list of near-duplicate headings, which
  reads worse and costs more.

---

# Forecasts (Horizon)

`internal/horizon` owns no measurements. It reads sets, the followed plan,
weights from all three places one can land (typed, synced, progress check),
waists and recovery from the slices that own them, and hands them to
`internal/horizon/forecast`, a leaf that is arithmetic with no model call.

Three rules hold everywhere in it, and anything added must keep them:

- **A forecast is a range.** Its width comes from replaying the same method on
  the person's own past (`forecast.Misses`, `BandFrom`), and coverage is scored
  out of sample. With too little history it says what is missing instead.
- **It says what tends to follow, never what causes what.** A what-if moves only
  what can be stood behind. Fatigue and what has gone untrained come from the
  load model in `internal/lifts/lift`; time off only pauses a strength trend,
  with no loss claimed over a break of a few weeks. An extra session never
  raises a strength forecast.
- **A lighter week is only ever suggested.** `forecast.SuggestDeload` needs two
  independent signs; the weekly review shows it and the person chooses.

The one table, `horizon_snapshots`, is the forecast as it was made, written on
Monday mornings and never rewritten, so that a track record of forecasts
actually made can replace the recomputed backtest once enough have come due.

---

# Training stats

`internal/trainingstats` is the history beside Horizon's forecast: each lift's
estimated max over time with its records marked, the heaviest set at each rep
count, and body weight with the trend under its noise. It owns no tables; its
arithmetic and the one-line read under each chart are in
`internal/trainingstats/tstat`.

What must stay true, so the same thing never reads two ways on two screens:

- **A lift's state comes from Horizon's classifier.** The series is
  `forecast.LiftHistories`, the state is `forecast.Progress`, and the slope and
  what is missing come from `forecast.ProgressEvidence`, which `Progress`
  itself reads. Horizon shows that state only for a lift it can also forecast
  (`forecast.ForecastLift`), so a lift may have a state here while Horizon
  still says insufficient. The two never give different states.
- **One rule for strength.** `lift.AdjustedE1RM` (sets of twelve reps or fewer,
  up to four reps in reserve credited) is what the records list
  (`lift.Records`), exercise bests, session recaps, awards, the forecast and
  these charts all measure by. A lift with no such set has no estimate.
- **One set of weigh-ins.** Weights are read through Horizon's own functions
  (`horizon.TypedWeighIns`, `SyncedWeighIns`, `CheckWeighIn`), by metric and
  never by the device that synced them.
- **A range only cuts what is drawn.** Records, states, the weight trend and
  its rate are computed on everything read, then cut to the window. Weights
  are read from one fixed day whatever the range, because the trend moves per
  reading and would otherwise be a different line in each.
- **A read is chosen by rule and worded by the catalogue** (`trainingstats.*`),
  with no model call. Numbers on the wire are kilograms and centimetres; only
  sentences are written in the person's units, converted before rounding.
- **Reading history records nothing.** The balance and plan blocks read past
  weeks through `workouts.PlannedWeeks` and `RecordedSchedule`, never
  `PlanSchedule` or `WeekProgress`, which record the week they are asked in.
- **Plan sessions are counted once.** A week's planned and finished sessions
  are `activity.PlanAdherence` over the schedule `/insights/training` counts
  by, so the weeks add up to that page's figure. A week that ended before the
  first plan was written has no plan, and the week it was written in counts
  from that day; over a span reaching back that far the two differ on purpose.
- **Planned sets come from the plan as it was.** Each week is read from the
  plan version in force when it ended (`PlanForIntakeAsOf`), at that week's
  volume. Done and planned sets per muscle are both `lift.MuscleWeights`, so
  they are fractional; the muscles card of `/lifts/stats` counts primary
  muscles in whole sets and is a different figure.
- **Weeks are the person's own** (`activity.WeekStart`), never UTC's.
- **A month's changes are measured as their own blocks measure them**, in the
  month and the one before, and kept only past a noise floor (`tstat.Rank`).
  The running month is compared day for day. A change has a direction and no
  verdict.
- **Load is a habit, not a hazard.** A week is compared with the person's own
  28-day average of daily sets. No read says what an amount of training does
  to a body.

---

# Adding a new domain

The checklist, in order:

1. Decide which of the three shapes it is. If it is a log, decide append-per-event
   or upsert-per-day. Copy the referenced migration.
2. Add a goose migration in `migrations/` (contiguous numbering) and a `db/queries.sql`,
   then register the package in `sqlc.yaml` and regenerate.
3. Build the slice: leaf domain package (`internal/<slice>/<thing>/<thing>.go`) with
   a `Summary()` method, then `repository.go`, `service.go`, `api.go`. Handlers
   call their own service, never their own repository.
4. Write a `context_source.go` and register it in `cmd/api/routes.go`. Prefer an
   existing `Context` heading over inventing one.
5. Add the routes to `docs/api/openapi.yaml` (the parity test in `cmd/api`
   fails until they match) and a golden for each response. This repository
   renders no pages: the screens are in `north-web-app` and `north-ios-app`.
6. If it needs background work: a `jobs.Kind` const plus payload struct in
   `internal/jobs/jobs.go`, and `worker.Register(...)` in `cmd/worker/main.go`.
   Recurring work is a sweep: `worker.RegisterPeriodic` enqueues it hourly and
   the handler decides, per person and in their own time zone, whether this
   is the hour to act (see `internal/awards/sweep.go`).
7. Add tests against a real Postgres via `testdb.New(t)`. There are no mocks;
   cross-slice dependencies are faked with small local interfaces.
8. Update this document.

---

# What is deliberately not modelled

- **No generic `Activity` supertype.** Workouts, cardio sessions and meals stay
  distinct types rather than rows in one polymorphic table. The abstraction would
  have to be invented before anything needs it, and North's rule is that structure
  earns its place by being demanded, not predicted.
- **No event-sourcing.** Logs are rows, not events with projections.
- **No per-domain check-in.** `check_ins` stays one row per day covering mood and
  energy overall. Splitting it per domain would ask people to file their feelings.
- **No cron-style scheduler.** Recurring work is an hourly sweep that checks
  each person's local time; see step 6 above.

These are current positions, not permanent ones. Each becomes worth revisiting when
something concrete is blocked by its absence — and when that happens, the reason
belongs in this section.
