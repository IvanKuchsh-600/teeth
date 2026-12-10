-- Теперь каждая оплата относится к конкретной работе.
-- Старые оплаты без привязки к работе разносим по неоплаченным работам
-- того же техника, начиная с самых старых. Остаток, которого не хватает
-- на целую работу, остаётся оплатой без привязки (аванс).
DO $$
DECLARE
    p RECORD;
    o RECORD;
    remaining BIGINT;
BEGIN
    FOR p IN SELECT * FROM payments WHERE order_id IS NULL ORDER BY paid_on, id LOOP
        remaining := p.amount;
        FOR o IN
            SELECT x.id, x.total - x.paid AS need
              FROM (SELECT ord.id, ord.received_on,
                           COALESCE((SELECT SUM(oi.quantity * oi.unit_price)
                                       FROM order_items oi WHERE oi.order_id = ord.id), 0) AS total,
                           COALESCE((SELECT SUM(pp.amount)
                                       FROM payments pp WHERE pp.order_id = ord.id), 0) AS paid
                      FROM orders ord
                     WHERE ord.technician_id = p.technician_id) x
             WHERE x.total > x.paid
             ORDER BY x.received_on, x.id
        LOOP
            EXIT WHEN remaining < o.need;
            INSERT INTO payments (technician_id, order_id, amount, method, paid_on, note, created_at)
            VALUES (p.technician_id, o.id, o.need, p.method, p.paid_on, p.note, p.created_at);
            remaining := remaining - o.need;
        END LOOP;

        IF remaining = 0 THEN
            DELETE FROM payments WHERE id = p.id;
        ELSIF remaining <> p.amount THEN
            UPDATE payments SET amount = remaining WHERE id = p.id;
        END IF;
    END LOOP;
END $$;
