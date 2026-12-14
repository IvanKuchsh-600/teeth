-- Отметки курьера по старым долгам: строка есть — работу оплатили курьеру в этот день.
-- По умолчанию старый долг не оплачен.
CREATE TABLE route_debt_marks (
    route_date    DATE        NOT NULL,
    order_id      BIGINT      NOT NULL REFERENCES orders (id) ON DELETE CASCADE,
    technician_id BIGINT      NOT NULL REFERENCES technicians (id) ON DELETE CASCADE,
    method        TEXT        NOT NULL CHECK (method IN ('cash', 'kaspi')),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (route_date, order_id)
);
CREATE INDEX route_debt_marks_tech_idx ON route_debt_marks (technician_id, route_date);

-- Маршруты, у которых отменяли завершение: автоматически в 17:00 они больше не закрываются.
CREATE TABLE route_reopens (
    courier_id BIGINT      NOT NULL REFERENCES couriers (id) ON DELETE CASCADE,
    route_date DATE        NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (courier_id, route_date)
);
