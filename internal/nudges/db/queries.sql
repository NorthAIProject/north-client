-- name: InsertNudge :one
INSERT INTO user_nudges (user_id, kind, dedupe_key, title, body, href)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (user_id, kind, dedupe_key) DO NOTHING
RETURNING *;

-- name: ListOpenNudges :many
SELECT * FROM user_nudges
WHERE user_id = $1 AND dismissed_at IS NULL
ORDER BY created_at DESC
LIMIT $2;

-- name: CountUnreadNudges :one
SELECT count(*)::int FROM user_nudges
WHERE user_id = $1 AND dismissed_at IS NULL AND read_at IS NULL;

-- name: MarkNudgeRead :one
UPDATE user_nudges
SET read_at = now()
WHERE id = $1 AND user_id = $2 AND dismissed_at IS NULL
RETURNING *;

-- name: OpenNudge :one
-- Follows a nudge. Unlike MarkNudgeRead it finds one already dismissed: the
-- banner stays on the lock screen after the bell's row was closed, and
-- tapping it still has to lead somewhere and be counted.
UPDATE user_nudges
SET read_at = COALESCE(read_at, now())
WHERE id = $1 AND user_id = $2
RETURNING *;

-- name: DismissNudgesBefore :exec
-- Closes the open nudges of these kinds raised for an earlier local day. Only
-- for kinds whose dedupe key is the day itself.
UPDATE user_nudges
SET dismissed_at = now(),
    read_at      = COALESCE(read_at, now())
WHERE user_id = sqlc.arg(user_id)
  AND kind = ANY(sqlc.arg(kinds)::text[])
  AND dedupe_key < sqlc.arg(day)::text
  AND dismissed_at IS NULL;

-- name: DismissNudge :one
UPDATE user_nudges
SET dismissed_at = now(),
    read_at      = COALESCE(read_at, now())
WHERE id = $1 AND user_id = $2 AND dismissed_at IS NULL
RETURNING *;

-- name: ResolveNudgesForDay :many
-- Closes every nudge of a kind raised for one local day: the day's own key,
-- or a key scoped under it ("2026-10-01:<reminder id>"). Rows already
-- dismissed keep their time and come back too, so a chat message that carried
-- one can still be edited.
UPDATE user_nudges
SET dismissed_at = COALESCE(dismissed_at, now()),
    read_at      = COALESCE(read_at, now())
WHERE user_id = sqlc.arg(user_id)
  AND kind = sqlc.arg(kind)
  AND (dedupe_key = sqlc.arg(day)::text OR dedupe_key LIKE sqlc.arg(day)::text || ':%')
RETURNING *;

-- name: CountNudgesForDay :one
-- How many nudges of these kinds were raised for one local day. The asks for
-- a check-in share one slot a day.
SELECT count(*)::int FROM user_nudges
WHERE user_id = sqlc.arg(user_id)
  AND kind = ANY(sqlc.arg(kinds)::text[])
  AND dedupe_key = sqlc.arg(day)::text;
