package store

import (
	"context"
	"strings"

	"projectzybi/internal/domain"
)

// CreatePayment сохраняет оплату от техника.
func (s *Store) CreatePayment(ctx context.Context, p domain.NewPayment) (int64, error) {
	p.Note = strings.TrimSpace(p.Note)
	if err := p.Validate(); err != nil {
		return 0, err
	}
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO payments (technician_id, amount, method, paid_on, note)
		SELECT id, $2, $3, $4, $5 FROM technicians WHERE id = $1
		RETURNING id`, p.TechnicianID, p.Amount, p.Method, p.PaidOn, p.Note).Scan(&id)
	if isNoRows(err) {
		return 0, domain.Invalid("кабинет не найден")
	}
	return id, err
}

// ListPayments возвращает оплаты за период (новые сверху).
func (s *Store) ListPayments(ctx context.Context, f domain.Filter) ([]domain.Payment, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT p.id, p.technician_id, t.name, p.order_id, p.amount, p.method, p.paid_on, p.note, p.created_at
		  FROM payments p JOIN technicians t ON t.id = p.technician_id
		 WHERE p.paid_on BETWEEN $1 AND $2
		   AND ($3::bigint = 0 OR p.technician_id = $3)
		 ORDER BY p.paid_on DESC, p.id DESC`, f.From, f.To, f.TechnicianID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []domain.Payment
	for rows.Next() {
		var p domain.Payment
		if err := rows.Scan(&p.ID, &p.TechnicianID, &p.TechnicianName, &p.OrderID,
			&p.Amount, &p.Method, &p.PaidOn, &p.Note, &p.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

// DeletePayment удаляет оплату.
func (s *Store) DeletePayment(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM payments WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}
