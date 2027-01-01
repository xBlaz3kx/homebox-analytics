-- +goose Up
-- A product is a group of records that describe the same thing.
CREATE TABLE products (
    id  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    seq BIGINT GENERATED ALWAYS AS IDENTITY
);

-- A record is one source's description of a product.
CREATE TABLE product_records (
    id          BIGINT PRIMARY KEY GENERATED ALWAYS AS IDENTITY,
    product_id  UUID        NOT NULL REFERENCES products (id),
    source      TEXT        NOT NULL,
    external_id TEXT        NOT NULL,
    version     TEXT        NOT NULL DEFAULT '',
    name        TEXT        NOT NULL,
    brand       TEXT        NOT NULL DEFAULT '',
    size        TEXT        NOT NULL DEFAULT '',
    categories  TEXT[]      NOT NULL DEFAULT '{}',
    description TEXT        NOT NULL DEFAULT '',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source, external_id)
);
CREATE INDEX product_records_product_id_idx ON product_records (product_id);

CREATE TABLE product_codes (
    record_id  BIGINT NOT NULL REFERENCES product_records (id) ON DELETE CASCADE,
    code       TEXT   NOT NULL,
    code_type  TEXT   NOT NULL,
    vendor     TEXT   NOT NULL DEFAULT '',
    vendor_key TEXT   NOT NULL DEFAULT '',
    -- Records with the same link_key are the same product. NULL when the code is ambiguous.
    link_key   TEXT,
    PRIMARY KEY (record_id, code_type, code, vendor_key)
);
CREATE INDEX product_codes_code_idx ON product_codes (code_type, code);
CREATE INDEX product_codes_link_key_idx ON product_codes (link_key);

-- +goose Down
DROP TABLE product_codes;
DROP TABLE product_records;
DROP TABLE products;
