-- Курьеры, которые утром развозят работы по кабинетам.
CREATE TABLE couriers (
    id         BIGSERIAL PRIMARY KEY,
    name       TEXT        NOT NULL,
    active     BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO couriers (name) VALUES ('Курьер 1'), ('Курьер 2');

-- Какой курьер обслуживает кабинет.
ALTER TABLE technicians
    ADD COLUMN courier_id BIGINT REFERENCES couriers (id) ON DELETE SET NULL;

-- День развоза работы: следующий рабочий день после приёма
-- (работы пятницы, субботы и воскресенья развозятся в понедельник).
ALTER TABLE orders ADD COLUMN deliver_on DATE;
UPDATE orders
   SET deliver_on = received_on + CASE EXTRACT(ISODOW FROM received_on)::int
                                      WHEN 5 THEN 3
                                      WHEN 6 THEN 2
                                      ELSE 1
                                  END;
ALTER TABLE orders ALTER COLUMN deliver_on SET NOT NULL;
CREATE INDEX orders_deliver_on_idx ON orders (deliver_on);

-- Оплаты, полученные курьером при закрытии маршрута, помечаются днём маршрута.
ALTER TABLE payments ADD COLUMN route_date DATE;
CREATE INDEX payments_route_idx ON payments (technician_id, route_date);

-- Отметки курьера по кабинету на день: без отметки кабинет отдаёт всё наличными.
CREATE TABLE route_marks (
    route_date    DATE        NOT NULL,
    technician_id BIGINT      NOT NULL REFERENCES technicians (id) ON DELETE CASCADE,
    mark          TEXT        NOT NULL CHECK (mark IN ('kaspi', 'partial', 'not_paid')),
    amount        BIGINT      NOT NULL DEFAULT 0 CHECK (amount >= 0),
    method        TEXT        NOT NULL DEFAULT 'cash' CHECK (method IN ('cash', 'kaspi')),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (route_date, technician_id)
);

-- Закрытые маршруты.
CREATE TABLE routes (
    courier_id BIGINT      NOT NULL REFERENCES couriers (id) ON DELETE CASCADE,
    route_date DATE        NOT NULL,
    collected  BIGINT      NOT NULL DEFAULT 0,
    closed_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (courier_id, route_date)
);
