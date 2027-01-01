-- +goose Up
-- +goose StatementBegin

-- Body fat as a real scan reported it, entered by the person. A point of its
-- own on the trend: it never moves an estimate and never reaches the model
-- that reads photos.
CREATE TABLE body_scans (
    id           uuid             PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid             NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    scanned_on   date             NOT NULL,
    method       text             NOT NULL CHECK (method IN ('dexa', 'bod_pod', 'hydrostatic', 'mri', 'other')),
    body_fat_pct double precision NOT NULL CHECK (body_fat_pct BETWEEN 1 AND 75),
    created_at   timestamptz      NOT NULL DEFAULT now()
);

CREATE INDEX body_scans_user_idx ON body_scans (user_id, scanned_on DESC, created_at DESC);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE body_scans;
-- +goose StatementEnd
