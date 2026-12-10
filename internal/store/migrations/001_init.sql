-- Техники, которые сдают работу.
CREATE TABLE technicians (
    id         BIGSERIAL PRIMARY KEY,
    name       TEXT        NOT NULL,
    phone      TEXT        NOT NULL DEFAULT '',
    note       TEXT        NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX technicians_name_uniq ON technicians (lower(name));

-- Справочник видов работ. Новые виды работ добавляются сюда.
CREATE TABLE services (
    id         BIGSERIAL PRIMARY KEY,
    code       TEXT    NOT NULL UNIQUE,
    name       TEXT    NOT NULL,
    unit_price BIGINT  NOT NULL CHECK (unit_price >= 0),
    active     BOOLEAN NOT NULL DEFAULT TRUE
);

INSERT INTO services (code, name, unit_price) VALUES
    ('zirconia', 'Цирконий', 1100),
    ('titanium', 'Титан',    700);

-- Приём работы от техника за день.
CREATE TABLE orders (
    id            BIGSERIAL PRIMARY KEY,
    technician_id BIGINT      NOT NULL REFERENCES technicians (id),
    received_on   DATE        NOT NULL,
    status        TEXT        NOT NULL DEFAULT 'accepted'
                  CHECK (status IN ('accepted', 'ready', 'delivered')),
    note          TEXT        NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX orders_received_on_idx ON orders (received_on);
CREATE INDEX orders_technician_idx ON orders (technician_id, received_on);

-- Строки работы. Цена копируется на момент приёма, чтобы смена цены не меняла историю.
CREATE TABLE order_items (
    id         BIGSERIAL PRIMARY KEY,
    order_id   BIGINT NOT NULL REFERENCES orders (id) ON DELETE CASCADE,
    service_id BIGINT NOT NULL REFERENCES services (id),
    quantity   INT    NOT NULL CHECK (quantity > 0),
    unit_price BIGINT NOT NULL CHECK (unit_price >= 0),
    UNIQUE (order_id, service_id)
);

-- Оплаты. order_id заполнен, если деньги оставили вместе с работой.
CREATE TABLE payments (
    id            BIGSERIAL PRIMARY KEY,
    technician_id BIGINT      NOT NULL REFERENCES technicians (id),
    order_id      BIGINT      REFERENCES orders (id) ON DELETE CASCADE,
    amount        BIGINT      NOT NULL CHECK (amount > 0),
    paid_on       DATE        NOT NULL,
    note          TEXT        NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX payments_paid_on_idx ON payments (paid_on);
CREATE INDEX payments_technician_idx ON payments (technician_id, paid_on);
CREATE INDEX payments_order_idx ON payments (order_id);
