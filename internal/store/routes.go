package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"projectzybi/internal/domain"
)

// Кабинеты курьера $1 на день маршрута $2: получено по маршруту, есть ли работа на развоз, отметка.
const routeStopsSQL = `
SELECT t.id, t.name, t.phone, t.note, t.billing, t.map_url, t.created_at,
       COALESCE((SELECT SUM(p.amount) FROM payments p
                  WHERE p.technician_id = t.id AND p.route_date = $2::date), 0)::bigint AS collected,
       EXISTS (SELECT 1 FROM orders o WHERE o.technician_id = t.id AND o.deliver_on = $2::date) AS has_delivery,
       m.mark, m.amount, m.method
  FROM technicians t
  LEFT JOIN route_marks m ON m.technician_id = t.id AND m.route_date = $2::date
 WHERE t.courier_id = $1
 ORDER BY lower(t.name)`

// dueOn сообщает, должна ли неоплаченная работа быть оплачена к дню маршрута:
// «сразу» — привезённая в этот день или раньше, «в конце месяца» — принятая до начала месяца.
func dueOn(o domain.Order, date time.Time) bool {
	if o.DeliverOn.After(date) {
		return false
	}
	if o.TechnicianBilling == domain.BillingMonthly {
		monthStart := time.Date(date.Year(), date.Month(), 1, 0, 0, 0, 0, time.UTC)
		return o.ReceivedOn.Before(monthStart)
	}
	return true
}

// unpaidDue — неоплаченные работы (кабинета или курьера), которые к дню date должны быть оплачены,
// от старых к новым.
func (s *Store) unpaidDue(ctx context.Context, f domain.Filter, date time.Time) ([]domain.RouteDebt, error) {
	f.UnpaidOnly = true
	orders, err := s.ListOrders(ctx, f)
	if err != nil {
		return nil, err
	}
	var list []domain.RouteDebt
	for i := len(orders) - 1; i >= 0; i-- { // ListOrders отдаёт от новых к старым
		o := orders[i]
		if left := o.Total() - o.PaidAmount; left > 0 && dueOn(o, date) {
			list = append(list, domain.RouteDebt{Order: o, Left: left})
		}
	}
	return list, nil
}

// Route возвращает маршрут курьера на день: кабинеты, что везти, сколько за сегодня и старые долги.
func (s *Store) Route(ctx context.Context, courierID int64, date time.Time) (domain.Route, error) {
	r := domain.Route{Date: date}
	err := s.pool.QueryRow(ctx, `SELECT id, name, active FROM couriers WHERE id = $1`, courierID).
		Scan(&r.Courier.ID, &r.Courier.Name, &r.Courier.Active)
	if isNoRows(err) {
		return r, domain.ErrNotFound
	}
	if err != nil {
		return r, err
	}

	err = s.pool.QueryRow(ctx, `SELECT collected, closed_at FROM routes WHERE courier_id = $1 AND route_date = $2`,
		courierID, date).Scan(&r.Collected, &r.ClosedAt)
	switch {
	case err == nil:
		r.Closed = true
	case !isNoRows(err):
		return r, err
	}
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM route_reopens WHERE courier_id = $1 AND route_date = $2)`,
		courierID, date).Scan(&r.Reopened); err != nil {
		return r, err
	}

	// Кабинеты и отметки по сегодняшней работе.
	rows, err := s.pool.Query(ctx, routeStopsSQL, courierID, date)
	if err != nil {
		return r, err
	}
	var stops []domain.RouteStop
	index := map[int64]int{}
	for rows.Next() {
		var st domain.RouteStop
		var mark, method *string
		var amount *int64
		if err := rows.Scan(&st.ID, &st.Name, &st.Phone, &st.Note, &st.Billing, &st.MapURL, &st.CreatedAt,
			&st.Collected, &st.HasDelivery, &mark, &amount, &method); err != nil {
			rows.Close()
			return r, err
		}
		st.CourierID, st.CourierName = courierID, r.Courier.Name
		if mark != nil {
			st.Mark = &domain.StopMark{Kind: domain.StopMarkKind(*mark)}
			if amount != nil {
				st.Mark.Amount = domain.Money(*amount)
			}
			if method != nil {
				st.Mark.Method = domain.PaymentMethod(*method)
			}
		}
		index[st.ID] = len(stops)
		stops = append(stops, st)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return r, err
	}

	// Отметки «оплатил» по старым долгам.
	paidBy := map[int64]domain.PaymentMethod{}
	mrows, err := s.pool.Query(ctx, `
		SELECT m.order_id, m.method FROM route_debt_marks m JOIN technicians t ON t.id = m.technician_id
		 WHERE m.route_date = $2 AND t.courier_id = $1`, courierID, date)
	if err != nil {
		return r, err
	}
	for mrows.Next() {
		var id int64
		var m domain.PaymentMethod
		if err := mrows.Scan(&id, &m); err != nil {
			mrows.Close()
			return r, err
		}
		paidBy[id] = m
	}
	mrows.Close()
	if err := mrows.Err(); err != nil {
		return r, err
	}

	// Неоплаченные работы: этого дня — в «сегодня», прошлых дней — в старые долги.
	f := domain.AllTime()
	f.CourierID = courierID
	debts, err := s.unpaidDue(ctx, f, date)
	if err != nil {
		return r, err
	}
	for _, d := range debts {
		pos, ok := index[d.Order.TechnicianID]
		if !ok {
			continue
		}
		if d.Order.DeliverOn.Equal(date) {
			stops[pos].Today = append(stops[pos].Today, d)
		} else {
			d.PaidBy = paidBy[d.Order.ID]
			stops[pos].Debts = append(stops[pos].Debts, d)
		}
	}

	// Что везти.
	f = domain.AllTime()
	f.DeliverOn = date
	f.CourierID = courierID
	orders, err := s.ListOrders(ctx, f)
	if err != nil {
		return r, err
	}
	for i := len(orders) - 1; i >= 0; i-- { // от старых к новым
		if pos, ok := index[orders[i].TechnicianID]; ok {
			stops[pos].Deliveries = append(stops[pos].Deliveries, orders[i])
		}
	}

	// В маршрут попадают кабинеты, куда везти работу или где есть долг.
	for _, st := range stops {
		if st.HasDelivery || len(st.Today) > 0 || len(st.Debts) > 0 || st.Collected > 0 {
			r.Stops = append(r.Stops, st)
		}
	}
	return r, nil
}

// routeClosedFor сообщает, закрыт ли маршрут курьера этого кабинета на день.
func (s *Store) routeClosedFor(ctx context.Context, technicianID int64, date time.Time) (bool, error) {
	var closed bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM routes r JOIN technicians t ON t.courier_id = r.courier_id
		                WHERE t.id = $1 AND r.route_date = $2)`, technicianID, date).Scan(&closed)
	return closed, err
}

// SetStopMark ставит отметку по сегодняшней работе кабинета (nil — убрать: отдаёт всё наличными).
func (s *Store) SetStopMark(ctx context.Context, date time.Time, technicianID int64, mark *domain.StopMark) error {
	closed, err := s.routeClosedFor(ctx, technicianID, date)
	if err != nil {
		return err
	}
	if closed {
		return domain.Invalid("маршрут на этот день уже завершён — сначала отмените завершение")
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
	_, err = s.pool.Exec(ctx, `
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

// SetDebtMarks отмечает старые долги кабинета оплаченными курьеру (method — наличные/Kaspi)
// или снимает отметку (method ""). orderID 0 — все старые долги кабинета сразу.
func (s *Store) SetDebtMarks(ctx context.Context, date time.Time, technicianID, orderID int64, method domain.PaymentMethod) error {
	if method != "" && !method.Valid() {
		return domain.Invalid("выберите способ оплаты: наличные или Kaspi")
	}
	closed, err := s.routeClosedFor(ctx, technicianID, date)
	if err != nil {
		return err
	}
	if closed {
		return domain.Invalid("маршрут на этот день уже завершён — сначала отмените завершение")
	}
	if method == "" {
		_, err := s.pool.Exec(ctx, `
			DELETE FROM route_debt_marks
			 WHERE route_date = $1 AND technician_id = $2 AND ($3::bigint = 0 OR order_id = $3)`,
			date, technicianID, orderID)
		return err
	}

	f := domain.AllTime()
	f.TechnicianID = technicianID
	debts, err := s.unpaidDue(ctx, f, date)
	if err != nil {
		return err
	}
	var ids []int64
	for _, d := range debts {
		if d.Order.DeliverOn.Before(date) && (orderID == 0 || d.Order.ID == orderID) {
			ids = append(ids, d.Order.ID)
		}
	}
	if len(ids) == 0 {
		return domain.Invalid("долг не найден — возможно, он уже оплачен")
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO route_debt_marks (route_date, order_id, technician_id, method)
		SELECT $1, id, $2, $3 FROM unnest($4::bigint[]) AS id
		ON CONFLICT (route_date, order_id) DO UPDATE SET method = EXCLUDED.method, updated_at = now()`,
		date, technicianID, method, ids)
	return err
}

// CloseRoute завершает маршрут: записывает оплату сегодняшних работ (без отметки — всё наличными)
// и старых долгов, отмеченных курьером. Возвращает сумму, полученную по маршруту.
func (s *Store) CloseRoute(ctx context.Context, courierID int64, date time.Time) (domain.Money, error) {
	route, err := s.Route(ctx, courierID, date)
	if err != nil {
		return 0, err
	}
	if route.Closed {
		return 0, domain.Invalid("маршрут уже завершён")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	tag, err := tx.Exec(ctx, `INSERT INTO routes (courier_id, route_date) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
		courierID, date)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() == 0 {
		return 0, domain.Invalid("маршрут уже завершён")
	}

	note := "Через курьера: " + route.Courier.Name
	var total domain.Money
	for _, st := range route.Stops {
		// Сегодняшняя работа: полученное разносится по работам дня от старых к новым.
		left, method := st.Collect()
		for _, d := range st.Today {
			if left <= 0 {
				break
			}
			pay := min(d.Left, left)
			if err := insertRoutePayment(ctx, tx, st.ID, d.Order.ID, courierID, date, pay, method, note); err != nil {
				return 0, err
			}
			left -= pay
			total += pay
		}
		// Старые долги, которые курьер отметил оплаченными.
		for _, d := range st.Debts {
			if d.PaidBy == "" {
				continue
			}
			if err := insertRoutePayment(ctx, tx, st.ID, d.Order.ID, courierID, date, d.Left, d.PaidBy,
				note+" (долг за "+d.Order.ReceivedOn.Format("02.01")+")"); err != nil {
				return 0, err
			}
			total += d.Left
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE routes SET collected = $3 WHERE courier_id = $1 AND route_date = $2`,
		courierID, date, total); err != nil {
		return 0, err
	}
	return total, tx.Commit(ctx)
}

func insertRoutePayment(ctx context.Context, tx pgx.Tx, technicianID, orderID, courierID int64, date time.Time,
	amount domain.Money, method domain.PaymentMethod, note string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO payments (technician_id, order_id, amount, method, paid_on, note, route_date, courier_id)
		VALUES ($1, $2, $3, $4, $5, $6, $5, $7)`,
		technicianID, orderID, amount, method, date, note, courierID)
	return err
}

// ReopenRoute отменяет завершение маршрута: удаляет записанные по нему оплаты,
// отметки курьера остаются. Такой маршрут больше не закрывается сам в 17:00.
func (s *Store) ReopenRoute(ctx context.Context, courierID int64, date time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	tag, err := tx.Exec(ctx, `DELETE FROM routes WHERE courier_id = $1 AND route_date = $2`, courierID, date)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.Invalid("маршрут не завершён")
	}
	if _, err := tx.Exec(ctx, `DELETE FROM payments WHERE courier_id = $1 AND route_date = $2`, courierID, date); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO route_reopens (courier_id, route_date) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
		courierID, date); err != nil {
		return err
	}
	return tx.Commit(ctx)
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
		return 0, domain.Invalid("на этот день уже есть завершённый маршрут — перенос невозможен")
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
	if _, err := tx.Exec(ctx, `DELETE FROM route_debt_marks WHERE route_date = $1`, from); err != nil {
		return 0, err
	}
	return tag.RowsAffected(), tx.Commit(ctx)
}
