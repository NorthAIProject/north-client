-- +goose Up
-- +goose StatementBegin

-- Sessions that left their day this week, in the order that was decided:
-- [{weekday, intake_id, day_index, outcome, to}], outcome moved or skipped.
-- Until now a week could only forget them, so a missed Tuesday vanished as
-- soon as the rest of the week was changed.
ALTER TABLE workout_weeks ADD COLUMN outcomes jsonb NOT NULL DEFAULT '[]';

-- The day someone took up the plan they follow, in their own time zone: what
-- "week 5 of 8" counts from. NULL is unknown.
ALTER TABLE workout_active_plans ADD COLUMN started_on date;

-- The first week that trained the plan is the best record there is. A plan
-- with no recorded week stays unknown rather than guessed.
UPDATE workout_active_plans a
SET started_on = (
    SELECT min(w.week_start)
    FROM workout_weeks w
    WHERE w.user_id = a.user_id
      AND w.slots @> jsonb_build_array(jsonb_build_object('intake_id', a.intake_id::text))
);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE workout_active_plans DROP COLUMN started_on;
ALTER TABLE workout_weeks DROP COLUMN outcomes;
-- +goose StatementEnd
