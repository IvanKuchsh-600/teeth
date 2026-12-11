package store

import (
	"context"
	"time"

	"projectzybi/internal/domain"
)

// CreateOrder сохраняет приём работы (и оплату, если оплатили сразу) одной транзакцией.
func (s *Store) CreateOrder(ctx context.Context, n domain.NewOrder) (int64, error) {
	if err := n.Validate(); err != nil {
		return 0, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM technicians WHERE id = $1)`, n.TechnicianID).Scan(&exists); err != nil {
		return 0, err
	}
	if !exists {
		return 0, domain.Invalid("кабинет не найден")
	}

	var id int64
	if err := tx.QueryRow(ctx,
		`INSERT INTO orders (technician_id, received_on, deliver_on, note) VALUES ($1, $2, $3, $4) RETURNING id`,
		n.TechnicianID, n.ReceivedOn, domain.NextWorkday(n.ReceivedOn), n.Note).Scan(&id); err != nil {
		return 0, err
	}

	var total domain.Money
	for _, it := range n.Items {
		if it.Quantity == 0 {
			continue
		}
		var price domain.Money
		err := tx.QueryRow(ctx, `SELECT unit_price FROM services WHERE id = $1 AND active`, it.ServiceID).Scan(&price)
		if isNoRows(err) {
			return 0, domain.Invalid("вид работы не найден или отключён")
		}
		if err != nil {
			return 0, err
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO order_items (order_id, service_id, quantity, unit_price) VALUES ($1, $2, $3, $4)`,
			id, it.ServiceID, it.Quantity, price); err != nil {
			return 0, err
		}
		total += domain.Money(it.Quantity) * price
	}

	if n.PaidNow && total > 0 {
		if _, err := tx.Exec(ctx,
			`INSERT INTO payments (technician_id, order_id, amount, method, paid_on, note)
			 VALUES ($1, $2, $3, $4, $5, 'Оплата при сдаче работы')`,
			n.TechnicianID, id, total, n.Method, n.ReceivedOn); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit(ctx)
}

// ListOrders возвращает работы за период (новые сверху) вместе со строками и статусом оплаты.
func (s *Store) ListOrders(ctx context.Context, f domain.Filter) ([]domain.Order, error) {
	var deliverOn *time.Time
	if !f.DeliverOn.IsZero() {
		deliverOn = &f.DeliverOn
	}
	rows, err := s.pool.Query(ctx, `
		SELECT x.id, x.technician_id, x.name, x.billing, x.received_on, x.deliver_on, x.status, x.note, x.created_at,
		       x.paid, x.method
		  FROM (SELECT o.id, o.technician_id, t.name, t.billing, o.received_on, o.deliver_on, o.status, o.note, o.created_at,
		               COALESCE((SELECT SUM(oi.quantity * oi.unit_price)
		                           FROM order_items oi WHERE oi.order_id = o.id), 0)::bigint AS total,
		               COALESCE((SELECT SUM(p.amount) FROM payments p WHERE p.order_id = o.id), 0)::bigint AS paid,
		               COALESCE((SELECT p.method FROM payments p WHERE p.order_id = o.id
		                          ORDER BY p.id DESC LIMIT 1), '') AS method
		          FROM orders o JOIN technicians t ON t.id = o.technician_id
		         WHERE o.received_on BETWEEN $1 AND $2
		           AND ($3::bigint = 0 OR o.technician_id = $3)
		           AND ($5::date IS NULL OR o.deliver_on = $5::date)
		           AND ($6::bigint = 0 OR t.courier_id = $6)
		           AND (NOT $7::boolean OR t.courier_id IS NULL)) x
		 WHERE NOT $4::boolean OR x.paid < x.total
		 ORDER BY x.received_on DESC, x.id DESC`,
		f.From, f.To, f.TechnicianID, f.UnpaidOnly, deliverOn, f.CourierID, f.NoCourier)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var orders []domain.Order
	index := map[int64]int{}
	var ids []int64
	for rows.Next() {
		var o domain.Order
		if err := rows.Scan(&o.ID, &o.TechnicianID, &o.TechnicianName, &o.TechnicianBilling, &o.ReceivedOn,
			&o.DeliverOn, &o.Status, &o.Note, &o.CreatedAt, &o.PaidAmount, &o.PaidMethod); err != nil {
			return nil, err
		}
		index[o.ID] = len(orders)
		ids = append(ids, o.ID)
		orders = append(orders, o)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return orders, nil
	}

	itemRows, err := s.pool.Query(ctx, `
		SELECT oi.order_id, oi.service_id, s.name, oi.quantity, oi.unit_price
		  FROM order_items oi JOIN services s ON s.id = oi.service_id
		 WHERE oi.order_id = ANY($1)
		 ORDER BY s.id`, ids)
	if err != nil {
		return nil, err
	}
	defer itemRows.Close()
	for itemRows.Next() {
		var orderID int64
		var it domain.OrderItem
		if err := itemRows.Scan(&orderID, &it.ServiceID, &it.ServiceName, &it.Quantity, &it.UnitPrice); err != nil {
			return nil, err
		}
		i := index[orderID]
		orders[i].Items = append(orders[i].Items, it)
	}
	return orders, itemRows.Err()
}

// SetOrdersPaid отмечает работы оплаченными: у уже оплаченных меняется способ оплаты,
// за неоплаченные записывается оплата недостающей суммы датой paidOn.
func (s *Store) SetOrdersPaid(ctx context.Context, ids []int64, method domain.PaymentMethod, paidOn time.Time) error {
	if err := domain.ValidateOrderIDs(ids); err != nil {
		return err
	}
	if !method.Valid() {
		return domain.Invalid("выберите способ оплаты: наличные или Kaspi")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	if _, err := tx.Exec(ctx, `UPDATE payments SET method = $2 WHERE order_id = ANY($1)`, ids, method); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO payments (technician_id, order_id, amount, method, paid_on, note)
		SELECT x.technician_id, x.id, x.total - x.paid, $2, $3, 'Оплата работы'
		  FROM (SELECT o.id, o.technician_id,
		               COALESCE((SELECT SUM(oi.quantity * oi.unit_price)
		                           FROM order_items oi WHERE oi.order_id = o.id), 0)::bigint AS total,
		               COALESCE((SELECT SUM(p.amount) FROM payments p WHERE p.order_id = o.id), 0)::bigint AS paid
		          FROM orders o
		         WHERE o.id = ANY($1)) x
		 WHERE x.total > x.paid`, ids, method, paidOn); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SetOrdersUnpaid снимает отметку об оплате: удаляет оплаты этих работ.
func (s *Store) SetOrdersUnpaid(ctx context.Context, ids []int64) error {
	if err := domain.ValidateOrderIDs(ids); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM payments WHERE order_id = ANY($1)`, ids)
	return err
}

// DeleteOrder удаляет работу вместе с её оплатами.
func (s *Store) DeleteOrder(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM orders WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}
