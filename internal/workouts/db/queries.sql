-- name: CreateIntake :one
INSERT INTO workout_intakes (user_id, goal, experience, days_per_week, session_minutes, equipment, limitations, imported, weekdays)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING *;

-- name: GetIntake :one
SELECT * FROM workout_intakes WHERE id = $1 AND user_id = $2;

-- LatestIntake is the newest set of answers the person actually gave. An
-- imported plan's intake row is skipped: it holds no answers.
-- name: LatestIntake :one
SELECT * FROM workout_intakes
WHERE user_id = $1 AND NOT imported
ORDER BY created_at DESC
LIMIT 1;

-- CreatePlan inserts both a freshly generated plan and an edited one: an edit
-- is a new row carrying its parent's intake and generation, not an UPDATE. See
-- migrations/20260827190000.
-- name: CreatePlan :one
INSERT INTO workout_plans (user_id, intake_id, name, plan, model, provider, source, edited_from)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING *;

-- name: GetPlan :one
SELECT * FROM workout_plans WHERE id = $1 AND user_id = $2;

-- name: LatestPlan :one
-- Feeds the coach's context, so it can reference the plan the user is actually
-- following instead of asking them to describe it again.
SELECT * FROM workout_plans
WHERE user_id = $1
ORDER BY created_at DESC
LIMIT 1;

-- name: ListPlans :many
SELECT * FROM workout_plans
WHERE user_id = $1
ORDER BY created_at DESC
LIMIT $2;

-- LatestPlanForIntake is the newest version of one plan.
--
-- The optimistic-concurrency check for editing. Scoped to the intake rather
-- than the account: "superseded" has to mean this plan changed under me, not
-- that a different plan was generated since. Comparing against the account's
-- newest row made every plan but the most recent one permanently uneditable,
-- which the plans list turned into a page of buttons that could only fail.
-- name: LatestPlanForIntake :one
SELECT * FROM workout_plans
WHERE user_id = $1 AND intake_id = $2
ORDER BY created_at DESC
LIMIT 1;

-- PlanForIntakeAsOf is the version of one plan that was the newest at a past
-- moment: what the person was following then, before any later edit. Rows are
-- never updated, so the answer for a moment never changes.
-- name: PlanForIntakeAsOf :one
SELECT * FROM workout_plans
WHERE user_id = $1 AND intake_id = $2 AND created_at <= $3
ORDER BY created_at DESC
LIMIT 1;

-- ListPlanVersions is every version of every plan, oldest first, without the
-- plan bodies: enough to say when the plan changed and how.
-- name: ListPlanVersions :many
SELECT p.id, p.intake_id, p.name, p.source, p.edited_from, p.created_at
FROM workout_plans p
WHERE p.user_id = $1
ORDER BY p.created_at, p.id;

-- ListCurrentPlans returns one row per plan: the version the person is
-- currently following.
--
-- A "plan" is an intake, not a row. Every generation creates a new
-- workout_intakes row, and an edit carries its parent's intake_id forward (see
-- Service.applyEdit), so all versions of a plan share it. Grouping on intake_id
-- is what avoids walking edited_from recursively, and avoids a column that
-- would have to be kept in step.
--
-- DISTINCT ON picks each plan's latest version; the wrapper re-sorts, because
-- DISTINCT ON requires its own expression to lead the ORDER BY. The LIMIT has
-- to sit outside for the same reason: applied to a result ordered by intake_id
-- it would keep an arbitrary set of plans rather than the most recent.
-- name: ListCurrentPlans :many
SELECT * FROM (
    SELECT DISTINCT ON (intake_id) *
    FROM workout_plans
    WHERE user_id = $1
    ORDER BY intake_id, created_at DESC
) AS current_plans
ORDER BY created_at DESC
LIMIT $2;

-- name: GetActivePlan :one
-- The newest version of the plan someone chose to follow.
SELECT p.* FROM workout_plans p
JOIN workout_active_plans a ON a.intake_id = p.intake_id AND a.user_id = p.user_id
WHERE a.user_id = $1
ORDER BY p.created_at DESC
LIMIT 1;

-- SetActivePlan keeps started_on when the plan is already the one followed.
-- name: SetActivePlan :exec
INSERT INTO workout_active_plans (user_id, intake_id, started_on)
VALUES ($1, $2, $3)
ON CONFLICT (user_id) DO UPDATE
SET started_on = CASE
        WHEN workout_active_plans.intake_id = EXCLUDED.intake_id THEN workout_active_plans.started_on
        ELSE EXCLUDED.started_on
    END,
    intake_id = EXCLUDED.intake_id,
    updated_at = now();

-- name: GetPlanStart :one
SELECT started_on FROM workout_active_plans WHERE user_id = $1 AND intake_id = $2;

-- name: GetWeek :one
SELECT * FROM workout_weeks WHERE user_id = $1 AND week_start = $2;

-- InsertWeekIfAbsent records a default week the first time it is read. Two
-- readers racing both compute the same week; the second simply loses.
-- name: InsertWeekIfAbsent :exec
INSERT INTO workout_weeks (user_id, week_start, slots, custom)
VALUES ($1, $2, $3, false)
ON CONFLICT (user_id, week_start) DO NOTHING;

-- name: UpsertWeek :exec
INSERT INTO workout_weeks (user_id, week_start, slots, outcomes, custom)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (user_id, week_start) DO UPDATE
SET slots = EXCLUDED.slots, outcomes = EXCLUDED.outcomes, custom = EXCLUDED.custom, updated_at = now();

-- name: DeleteWeek :exec
DELETE FROM workout_weeks WHERE user_id = $1 AND week_start = $2;

-- PreviousWeekWithIntake is the latest recorded week before week_start that
-- had any of a plan's sessions: where that plan's rotation stopped. A week
-- whose sessions were all skipped counts, or they would come back.
-- name: PreviousWeekWithIntake :one
SELECT * FROM workout_weeks
WHERE user_id = $1
  AND week_start < $2
  AND (slots @> jsonb_build_array(jsonb_build_object('intake_id', sqlc.arg(intake_id)::text))
    OR outcomes @> jsonb_build_array(jsonb_build_object('intake_id', sqlc.arg(intake_id)::text)))
ORDER BY week_start DESC
LIMIT 1;

-- name: ListWeeksBetween :many
SELECT * FROM workout_weeks
WHERE user_id = $1 AND week_start >= $2 AND week_start < $3
ORDER BY week_start;
