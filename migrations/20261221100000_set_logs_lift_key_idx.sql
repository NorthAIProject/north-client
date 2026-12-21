-- +goose NO TRANSACTION
-- +goose Up

-- One lift's sets, by the key the app knows a lift by: the catalog slug when
-- there is one, the name as typed otherwise (lift.KeyFor). The expression is
-- the one the queries filter on, character for character, or the planner
-- will not use the index. It serves a lift's rep records and any other
-- per-lift read; the older set_logs_user_exercise_idx keys on the name
-- alone, which a catalog lift logged under two spellings splits in two.
--
-- Concurrently, because sets are logged mid-workout and a plain build would
-- block every insert for as long as it took. That needs NO TRANSACTION.
--
-- The drop is for a retry: a failed concurrent build leaves an invalid index
-- under this name, and IF NOT EXISTS would accept it (see
-- 20261104100000_jobs_active_kind_user_idx.sql).
DROP INDEX CONCURRENTLY IF EXISTS set_logs_user_lift_key_idx;

CREATE INDEX CONCURRENTLY set_logs_user_lift_key_idx ON set_logs (
    user_id,
    (CASE WHEN exercise_slug <> '' THEN exercise_slug ELSE lower(btrim(exercise_name)) END),
    performed_at
);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS set_logs_user_lift_key_idx;
