-- name: RepRecords :many
-- The heaviest loaded working set at each exact rep count from 1 to 12 for
-- one lift, over everything the person has logged. On a tie the earliest
-- counts: a record is the day it was first reached. The key expression is
-- lift.KeyFor's, and the one set_logs_user_lift_key_idx is built on.
SELECT DISTINCT ON (reps) reps, weight_kg, log_date
FROM set_logs
WHERE user_id = sqlc.arg(user_id)
  AND (CASE WHEN exercise_slug <> '' THEN exercise_slug ELSE lower(btrim(exercise_name)) END) = sqlc.arg(key)::text
  AND kind <> 'warmup'
  AND weight_kg > 0
  AND reps BETWEEN 1 AND 12
ORDER BY reps, weight_kg DESC, performed_at ASC;

-- name: LiftIdentity :one
-- What a lift is called: the slug and name of its newest set, so a rename
-- shows its latest spelling. No row for a lift never logged.
SELECT exercise_slug, exercise_name
FROM set_logs
WHERE user_id = sqlc.arg(user_id)
  AND (CASE WHEN exercise_slug <> '' THEN exercise_slug ELSE lower(btrim(exercise_name)) END) = sqlc.arg(key)::text
ORDER BY performed_at DESC
LIMIT 1;
