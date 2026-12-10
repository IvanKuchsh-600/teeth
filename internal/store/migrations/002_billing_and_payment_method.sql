-- Как техник рассчитывается: сразу при сдаче работы или в конце месяца.
ALTER TABLE technicians
    ADD COLUMN billing TEXT NOT NULL DEFAULT 'immediate'
    CHECK (billing IN ('immediate', 'monthly'));

-- Способ оплаты: наличные или Kaspi. Старые оплаты считаем наличными.
ALTER TABLE payments
    ADD COLUMN method TEXT NOT NULL DEFAULT 'cash'
    CHECK (method IN ('cash', 'kaspi'));
