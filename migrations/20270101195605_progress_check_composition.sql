-- +goose Up
-- +goose StatementBegin

-- What body composition is worked out from. The results are not stored: they
-- are arithmetic on these columns, done on read, so a better formula does not
-- leave old rows behind.
ALTER TABLE progress_checks
    ADD COLUMN neck_cm          double precision CHECK (neck_cm BETWEEN 20 AND 80),
    -- The narrowest waist, which the women's tape equation is built on.
    -- waist_cm stays the waist at the navel, which the men's uses.
    ADD COLUMN waist_narrow_cm  double precision CHECK (waist_narrow_cm BETWEEN 40 AND 250),
    -- Height and equation as they were on the day, so changing either later
    -- does not rewrite an old result.
    ADD COLUMN height_cm        double precision CHECK (height_cm BETWEEN 50 AND 250),
    ADD COLUMN equation_profile text NOT NULL DEFAULT '' CHECK (equation_profile IN ('', 'male', 'female', 'skip')),
    ADD COLUMN pose_state       text NOT NULL DEFAULT '' CHECK (pose_state IN ('', 'relaxed', 'flexed')),
    -- The measurements a photo filled in. They are never used as tape
    -- readings. NULL is a check from a client that did not say.
    ADD COLUMN estimated_fields text[];

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE progress_checks
    DROP COLUMN estimated_fields,
    DROP COLUMN pose_state,
    DROP COLUMN equation_profile,
    DROP COLUMN height_cm,
    DROP COLUMN waist_narrow_cm,
    DROP COLUMN neck_cm;
-- +goose StatementEnd
