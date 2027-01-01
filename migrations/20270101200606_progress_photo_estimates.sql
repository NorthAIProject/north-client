-- +goose Up
-- +goose StatementBegin

-- A model's reading of body fat from progress photos. The photos themselves
-- are not kept here or because of this row: it holds the validated range and
-- what it rested on.
--
-- check_id is empty between the reading and the save. An unsaved row older
-- than a day is removed on that person's next reading.
CREATE TABLE progress_photo_estimates (
    id                  uuid             PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id             uuid             NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    check_id            uuid             UNIQUE REFERENCES progress_checks (id) ON DELETE CASCADE,
    low_pct             double precision NOT NULL CHECK (low_pct >= 3),
    high_pct            double precision NOT NULL CHECK (high_pct <= 65),
    quality             text             NOT NULL CHECK (quality IN ('usable', 'limited')),
    lighting            text             NOT NULL,
    poses               text[]           NOT NULL,
    pose_state          text             NOT NULL DEFAULT '' CHECK (pose_state IN ('', 'relaxed', 'flexed')),
    visual_cues         text[]           NOT NULL DEFAULT '{}',
    uncertainty_factors text[]           NOT NULL DEFAULT '{}',
    -- Who read the photos, as the person was told before sending.
    provider_label      text             NOT NULL,
    -- What answered, so a trend can mark where the reader changed. Empty when
    -- the provider did not say.
    model               text             NOT NULL DEFAULT '',
    prompt_version      integer          NOT NULL,
    created_at          timestamptz      NOT NULL DEFAULT now(),

    CHECK (low_pct < high_pct)
);

CREATE INDEX progress_photo_estimates_user_idx ON progress_photo_estimates (user_id, created_at);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE progress_photo_estimates;
-- +goose StatementEnd
