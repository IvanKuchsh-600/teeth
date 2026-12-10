package store

import (
	"context"

	"projectzybi/internal/domain"
)

// Summary считает итоги за период: работы по видам и полученные деньги.
func (s *Store) Summary(ctx context.Context, f domain.Filter) (domain.Summary, error) {
	sum := domain.Summary{From: f.From, To: f.To}

	rows, err := s.pool.Query(ctx, `
		SELECT s.id, s.name, SUM(oi.quantity)::bigint, SUM(oi.quantity * oi.unit_price)::bigint
		  FROM order_items oi
		  JOIN orders o   ON o.id = oi.order_id
		  JOIN services s ON s.id = oi.service_id
		 WHERE o.received_on BETWEEN $1 AND $2
		   AND ($3::bigint = 0 OR o.technician_id = $3)
		 GROUP BY s.id, s.name
		 ORDER BY s.id`, f.From, f.To, f.TechnicianID)
	if err != nil {
		return sum, err
	}
	defer rows.Close()
	for rows.Next() {
		var st domain.ServiceTotal
		var qty int64
		if err := rows.Scan(&st.ServiceID, &st.ServiceName, &qty, &st.Amount); err != nil {
			return sum, err
		}
		st.Quantity = int(qty)
		sum.ByService = append(sum.ByService, st)
		sum.Units += st.Quantity
		sum.Work += st.Amount
	}
	if err := rows.Err(); err != nil {
		return sum, err
	}

	// Сколько из принятых за период работ уже оплачено и сколько ещё нет.
	err = s.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(LEAST(x.paid, x.total)), 0)::bigint,
		       COALESCE(SUM(GREATEST(x.total - x.paid, 0)), 0)::bigint
		  FROM (SELECT COALESCE((SELECT SUM(oi.quantity * oi.unit_price)
		                           FROM order_items oi WHERE oi.order_id = o.id), 0)::bigint AS total,
		               COALESCE((SELECT SUM(p.amount) FROM payments p WHERE p.order_id = o.id), 0)::bigint AS paid
		          FROM orders o
		         WHERE o.received_on BETWEEN $1 AND $2
		           AND ($3::bigint = 0 OR o.technician_id = $3)) x`,
		f.From, f.To, f.TechnicianID).Scan(&sum.WorkPaid, &sum.WorkUnpaid)
	if err != nil {
		return sum, err
	}

	err = s.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount) FILTER (WHERE method = 'cash'), 0)::bigint,
		       COALESCE(SUM(amount) FILTER (WHERE method = 'kaspi'), 0)::bigint
		  FROM payments
		 WHERE paid_on BETWEEN $1 AND $2
		   AND ($3::bigint = 0 OR technician_id = $3)`, f.From, f.To, f.TechnicianID).Scan(&sum.PaidCash, &sum.PaidKaspi)
	sum.Paid = sum.PaidCash + sum.PaidKaspi
	return sum, err
}
