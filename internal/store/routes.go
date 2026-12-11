package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"projectzybi/internal/domain"
)

// Кабинеты курьера $1 на день маршрута $2 с суммами к получению.
//   - due      — неоплаченные работы, которые к этому дню должны быть оплачены:
//     «сразу» — доставленные в этот день или раньше,
//     «в конце месяца» — принятые до начала месяца;
//   - old_debt — то же без работ этого дня (долг с прошлых дней);
//   - credit   — аванс (оплаты без привязки к работе);
//   - collected — получено по этому маршруту (после закрытия).
//
// Условие «к оплате» совпадает с allocateSQL.
const routeStopsSQL = `
WITH ot AS (
    SELECT o.id, o.technician_id, o.received_on, o.deliver_on,
           COALESCE((SELECT SUM(oi.quantity * oi.unit_price)
                       FROM order_items oi WHERE oi.order_id = o.id), 0)::bigint AS total,
           COALESCE((SELECT SUM(p.amount) FROM payments p WHERE p.order_id = o.id), 0)::bigint AS paid
      FROM orders o JOIN technicians tt ON tt.id = o.technician_id
     WHERE tt.courier_id = $1 AND o.deliver_on <= $2::date
)
SELECT t.id, t.name, t.phone, t.note, t.billing, t.created_at,
       COALESCE((SELECT SUM(ot.total - ot.paid) FROM ot
                  WHERE ot.technician_id = t.id AND ot.paid < ot.total
                    AND (t.billing <> 'monthly'
                         OR ot.received_on < date_trunc('month', $2::date)::date)), 0)::bigint AS due,
       COALESCE((SELECT SUM(ot.total - ot.paid) FROM ot
                  WHERE ot.technician_id = t.id AND ot.paid < ot.total
                    AND CASE WHEN t.billing = 'monthly'
                             THEN ot.received_on < date_trunc('month', $2::date)::date
                             ELSE ot.deliver_on < $2::date END), 0)::bigint AS old_debt,
       COALESCE((SELECT SUM(p.amount) FROM payments p
                  WHERE p.technician_id = t.id AND p.order_id IS NULL), 0)::bigint AS credit,
       COALESCE((SELECT SUM(p.amount) FROM payments p
                  WHERE p.technician_id = t.id AND p.route_date = $2::date), 0)::bigint AS collected,
       EXISTS (SELECT 1 FROM orders o WHERE o.technician_id = t.id AND o.deliver_on = $2::date) AS has_delivery,
       m.mark, m.amount, m.method
  FROM technicians t
  LEFT JOIN route_marks m ON m.technician_id = t.id AND m.route_date = $2::date
 WHERE t.courier_id = $1
 ORDER BY lower(t.name)`

// Неоплаченные работы кабинета $1, которые к дню $2 должны быть оплачены, от старых к новым.
const allocateSQL = `
SELECT x.id, x.total - x.paid
  FROM (SELECT o.id, o.received_on,
               COALESCE((SELECT SUM(oi.quantity * oi.unit_price)
                           FROM order_items oi WHERE oi.order_id = o.id), 0)::bigint AS total,
               COALESCE((SELECT SUM(p.amount) FROM payments p WHERE p.order_id = o.id), 0)::bigint AS paid
          FROM orders o JOIN technicians t ON t.id = o.technician_id
         WHERE o.technician_id = $1 AND o.deliver_on <= $2::date
           AND (t.billing <> 'monthly' OR o.received_on < date_trunc('month', $2::date)::date)) x
 WHERE x.total > x.paid
 ORDER BY x.received_on, x.id`

// Route возвращает маршрут курьера на день: кабинеты, что везти, сколько забрать.
func (s *Store) Route(ctx context.Context, courierID int64, date time.Time) (domain.Route, error) {
	r, index, err := s.loadRoute(ctx, s.pool, courierID, date)
	if err != nil {
		return r, err
	}
	f := domain.AllTime()
	f.DeliverOn = date
	f.CourierID = courierID
	orders, err := s.ListOrders(ctx, f)
	if err != nil {
		return r, err
	}
	for i := len(orders) - 1; i >= 0; i-- { // от старых к новым
		o := orders[i]
		if pos, ok := index[o.TechnicianID]; ok {
			r.Stops[pos].Deliveries = append(r.Stops[pos].Deliveries, o)
		}
	}
	return r, nil
}

// loadRoute читает маршрут без списка работ. index — позиция кабинета в r.Stops.
func (s *Store) loadRoute(ctx context.Context, q querier, courierID int64, date time.Time) (domain.Route, map[int64]int, error) {
	r := domain.Route{Date: date}
	index := map[int64]int{}

	err := q.QueryRow(ctx, `SELECT id, name, active FROM couriers WHERE id = $1`, courierID).
		Scan(&r.Courier.ID, &r.Courier.Name, &r.Courier.Active)
	if isNoRows(err) {
		return r, index, domain.ErrNotFound
	}
	if err != nil {
		return r, index, err
	}

	err = q.QueryRow(ctx, `SELECT collected, closed_at FROM routes WHERE courier_id = $1 AND route_date = $2`,
		courierID, date).Scan(&r.Collected, &r.ClosedAt)
	switch {
	case err == nil:
		r.Closed = true
	case !isNoRows(err):
		return r, index, err
	}

	rows, err := q.Query(ctx, routeStopsSQL, courierID, date)
	if err != nil {
		return r, index, err
	}
	defer rows.Close()
	for rows.Next() {
		var st domain.RouteStop
		var credit domain.Money
		var mark, method *string
		var amount *int64
		if err := rows.Scan(&st.ID, &st.Name, &st.Phone, &st.Note, &st.Billing, &st.CreatedAt,
			&st.Due, &st.OldDebt, &credit, &st.Collected, &st.HasDelivery, &mark, &amount, &method); err != nil {
			return r, index, err
		}
		st.CourierID, st.CourierName = courierID, r.Courier.Name
		// Аванс уменьшает сумму к получению.
		st.Due -= credit
		if st.Due < 0 {
			st.Due = 0
		}
		st.OldDebt = min(st.OldDebt, st.Due)
		if mark != nil {
			st.Mark = &domain.StopMark{Kind: domain.StopMarkKind(*mark)}
			if amount != nil {
				st.Mark.Amount = domain.Money(*amount)
			}
			if method != nil {
				st.Mark.Method = domain.PaymentMethod(*method)
			}
		}
		// В маршрут попадают кабинеты, куда везти работу или где забрать деньги.
		if !st.HasDelivery && st.Due <= 0 && st.Collected <= 0 {
			continue
		}
		index[st.ID] = len(r.Stops)
		r.Stops = append(r.Stops, st)
	}
	return r, index, rows.Err()
}

// SetStopMark ставит отметку курьера по кабинету на день (nil — убрать, действует отметка по умолчанию).
func (s *Store) SetStopMark(ctx context.Context, date time.Time, technicianID int64, mark *domain.StopMark) error {
	var closed bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM routes r JOIN technicians t ON t.courier_id = r.courier_id
		                WHERE t.id = $1 AND r.route_date = $2)`, technicianID, date).Scan(&closed); err != nil {
		return err
	}
	if closed {
		return domain.Invalid("маршрут на этот день уже закрыт")
	}
	if mark == nil {
		_, err := s.pool.Exec(ctx, `DELETE FROM route_marks WHERE route_date = $1 AND technician_id = $2`, date, technicianID)
		return err
	}
	if err := mark.Validate(); err != nil {
		return err
	}
	method := mark.Method
	if !method.Valid() {
		method = domain.MethodCash
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO route_marks (route_date, technician_id, mark, amount, method)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (route_date, technician_id) DO UPDATE
		   SET mark = EXCLUDED.mark, amount = EXCLUDED.amount, method = EXCLUDED.method, updated_at = now()`,
		date, technicianID, mark.Kind, mark.Amount, method)
	if isForeignKeyViolation(err) {
		return domain.Invalid("кабинет не найден")
	}
	return err
}

// CloseRoute закрывает маршрут: по каждому кабинету записывает полученные деньги
// (без отметки: везли работу — всё наличными, только долг — не отдал)
// и разносит их по работам, начиная с самых старых.
// Возвращает сумму, полученную по маршруту.
func (s *Store) CloseRoute(ctx context.Context, courierID int64, date time.Time) (domain.Money, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	tag, err := tx.Exec(ctx, `INSERT INTO routes (courier_id, route_date) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
		courierID, date)
	if isForeignKeyViolation(err) {
		return 0, domain.ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() == 0 {
		return 0, domain.Invalid("маршрут уже закрыт")
	}

	route, _, err := s.loadRoute(ctx, tx, courierID, date)
	if err != nil {
		return 0, err
	}
	var total domain.Money
	for _, st := range route.Stops {
		amount, method := st.Collect()
		if amount <= 0 {
			continue
		}
		if err := allocatePayment(ctx, tx, st.ID, courierID, date, amount, method, "Через курьера: "+route.Courier.Name); err != nil {
			return 0, err
		}
		total += amount
	}
	if _, err := tx.Exec(ctx, `UPDATE routes SET collected = $3 WHERE courier_id = $1 AND route_date = $2`,
		courierID, date, total); err != nil {
		return 0, err
	}
	return total, tx.Commit(ctx)
}

// allocatePayment записывает оплату кабинета, разнося её по неоплаченным работам от старых к новым.
// Последняя работа может оказаться оплаченной частично; лишнее становится авансом.
func allocatePayment(ctx context.Context, tx pgx.Tx, technicianID, courierID int64, date time.Time,
	amount domain.Money, method domain.PaymentMethod, note string) error {
	type need struct {
		orderID int64
		amount  domain.Money
	}
	rows, err := tx.Query(ctx, allocateSQL, technicianID, date)
	if err != nil {
		return err
	}
	var needs []need
	for rows.Next() {
		var n need
		if err := rows.Scan(&n.orderID, &n.amount); err != nil {
			rows.Close()
			return err
		}
		needs = append(needs, n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	left := amount
	for _, n := range needs {
		if left <= 0 {
			break
		}
		pay := min(n.amount, left)
		if _, err := tx.Exec(ctx, `
			INSERT INTO payments (technician_id, order_id, amount, method, paid_on, note, route_date, courier_id)
			VALUES ($1, $2, $3, $4, $5, $6, $5, $7)`,
			technicianID, n.orderID, pay, method, date, note, courierID); err != nil {
			return err
		}
		left -= pay
	}
	if left > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO payments (technician_id, amount, method, paid_on, note, route_date, courier_id)
			VALUES ($1, $2, $3, $4, $5, $4, $6)`,
			technicianID, left, method, date, note+" (аванс)", courierID); err != nil {
			return err
		}
	}
	return nil
}

// MoveDeliveries переносит весь развоз с одного дня на другой (например, из-за праздника).
func (s *Store) MoveDeliveries(ctx context.Context, from, to time.Time) (int64, error) {
	if from.Equal(to) {
		return 0, domain.Invalid("выберите другой день")
	}
	var closed bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM routes WHERE route_date = $1)`, from).Scan(&closed); err != nil {
		return 0, err
	}
	if closed {
		return 0, domain.Invalid("на этот день уже есть закрытый маршрут — перенос невозможен")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	tag, err := tx.Exec(ctx, `UPDATE orders SET deliver_on = $2 WHERE deliver_on = $1`, from, to)
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM route_marks WHERE route_date = $1`, from); err != nil {
		return 0, err
	}
	return tag.RowsAffected(), tx.Commit(ctx)
}
