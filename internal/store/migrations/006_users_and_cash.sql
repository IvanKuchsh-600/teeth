-- Пользователи: владелец и курьеры. Аккаунты курьерам создаёт владелец.
CREATE TABLE users (
    id            BIGSERIAL PRIMARY KEY,
    login         TEXT        NOT NULL,
    password_hash TEXT        NOT NULL,
    role          TEXT        NOT NULL CHECK (role IN ('owner', 'courier')),
    courier_id    BIGINT      REFERENCES couriers (id) ON DELETE SET NULL,
    active        BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX users_login_uniq ON users (lower(login));

-- Сессии входа. Хранится только хеш токена из cookie.
CREATE TABLE sessions (
    token_hash TEXT        PRIMARY KEY,
    user_id    BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX sessions_user_idx ON sessions (user_id);
CREATE INDEX sessions_expires_idx ON sessions (expires_at);

-- Какой курьер получил деньги (для «на руках у курьера»).
ALTER TABLE payments ADD COLUMN courier_id BIGINT REFERENCES couriers (id) ON DELETE SET NULL;
UPDATE payments p
   SET courier_id = t.courier_id
  FROM technicians t
 WHERE p.technician_id = t.id AND p.route_date IS NOT NULL;
CREATE INDEX payments_courier_idx ON payments (courier_id);

-- Курьер сдал наличные владельцу.
CREATE TABLE cash_handovers (
    id         BIGSERIAL PRIMARY KEY,
    courier_id BIGINT      NOT NULL REFERENCES couriers (id) ON DELETE CASCADE,
    amount     BIGINT      NOT NULL CHECK (amount > 0),
    handed_on  DATE        NOT NULL,
    note       TEXT        NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX cash_handovers_courier_idx ON cash_handovers (courier_id);

-- Явная отметка «отдал всё наличными» (нужна для кабинетов, где только забрать долг).
ALTER TABLE route_marks DROP CONSTRAINT route_marks_mark_check;
ALTER TABLE route_marks ADD CONSTRAINT route_marks_mark_check
    CHECK (mark IN ('cash', 'kaspi', 'partial', 'not_paid'));

-- Служебные настройки. autoclose_from — с какого дня маршруты закрываются автоматически
-- (более ранние дни не трогаем, чтобы не записать старые работы как оплаченные).
CREATE TABLE app_meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
INSERT INTO app_meta (key, value) VALUES ('autoclose_from', to_char(current_date, 'YYYY-MM-DD'));
