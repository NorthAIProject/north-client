-- +goose Up
-- +goose StatementBegin

-- The meal plan someone follows. No row means the newest one, so nobody has
-- to choose, and deleting the followed plan falls back to that.
CREATE TABLE meal_active_plans (
    user_id      uuid        PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    meal_plan_id uuid        NOT NULL REFERENCES meal_plans (id) ON DELETE CASCADE,
    updated_at   timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX meal_active_plans_plan_idx ON meal_active_plans (meal_plan_id);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE meal_active_plans;
-- +goose StatementEnd
