-- +goose Up
-- Orders of materials from a partner store (acceptance HT-016). Lines keep
-- the product as it was listed when ordered: its name, unit and price.
CREATE TABLE IF NOT EXISTS orders (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- code is short, shown at the store when picking up.
    code TEXT NOT NULL UNIQUE,
    store_id BIGINT NOT NULL REFERENCES store_profiles (account_id) ON DELETE CASCADE,
    buyer_id BIGINT NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    handover TEXT NOT NULL CHECK (handover IN ('pickup', 'delivery')),
    address TEXT NOT NULL DEFAULT '',
    note TEXT NOT NULL DEFAULT '',
    -- Rupiah, the store's fee when ordered; 0 for pickup.
    delivery_fee BIGINT NOT NULL DEFAULT 0 CHECK (delivery_fee >= 0),
    status TEXT NOT NULL CHECK (status IN ('placed', 'changed', 'accepted', 'ready', 'handed_over', 'received', 'rejected', 'cancelled', 'expired')),
    cancelled_by TEXT NOT NULL DEFAULT '' CHECK (cancelled_by IN ('', 'buyer', 'store')),
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    -- answer_by: when a placed or changed order expires.
    answer_by TIMESTAMPTZ,
    ready_at TIMESTAMPTZ,
    handed_over_at TIMESTAMPTZ,
    received_at TIMESTAMPTZ,
    CHECK ((status IN ('placed', 'changed')) = (answer_by IS NOT NULL))
);
CREATE INDEX IF NOT EXISTS orders_buyer ON orders (buyer_id, created_at DESC);
CREATE INDEX IF NOT EXISTS orders_store ON orders (store_id, created_at DESC);
CREATE INDEX IF NOT EXISTS orders_due ON orders (answer_by) WHERE answer_by IS NOT NULL;
CREATE INDEX IF NOT EXISTS orders_handed_over ON orders (handed_over_at) WHERE status = 'handed_over';

CREATE TABLE IF NOT EXISTS order_lines (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    order_id BIGINT NOT NULL REFERENCES orders (id) ON DELETE CASCADE,
    -- NULL once the store deletes the product; the line stays.
    product_id BIGINT REFERENCES products (id) ON DELETE SET NULL,
    name TEXT NOT NULL,
    unit TEXT NOT NULL,
    price BIGINT NOT NULL CHECK (price > 0),
    quantity INT NOT NULL CHECK (quantity BETWEEN 1 AND 9999),
    sold_out BOOLEAN NOT NULL DEFAULT false
);
CREATE INDEX IF NOT EXISTS order_lines_order ON order_lines (order_id, id);

-- +goose Down
DROP TABLE IF EXISTS order_lines;
DROP TABLE IF EXISTS orders;
