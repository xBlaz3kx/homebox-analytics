-- +goose Up
-- Total weight (kg) or volume (l) of a purchase, so prices can be compared per kg or litre.
ALTER TABLE events
    ADD COLUMN measure      NUMERIC CHECK (measure > 0),
    ADD COLUMN measure_unit TEXT NOT NULL DEFAULT '' CHECK (measure_unit IN ('', 'kg', 'l')),
    ADD CONSTRAINT events_measure_has_unit CHECK ((measure IS NULL) = (measure_unit = ''));

-- +goose Down
ALTER TABLE events
    DROP COLUMN measure,
    DROP COLUMN measure_unit;
