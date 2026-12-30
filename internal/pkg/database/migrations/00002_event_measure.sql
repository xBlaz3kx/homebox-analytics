-- +goose Up
-- Total weight (kg) or volume (l) of a purchase, so prices can be compared per kg or litre:
-- {"amount": 0.634, "unit": "kg"}
ALTER TABLE events
    ADD COLUMN measure JSONB
        CONSTRAINT events_measure_valid CHECK (
            measure IS NULL
            -- A missing key yields NULL, which a CHECK would accept.
            OR COALESCE((measure ->> 'amount')::numeric > 0 AND measure ->> 'unit' IN ('kg', 'l'), false)
        );

-- +goose Down
ALTER TABLE events
    DROP COLUMN measure;
