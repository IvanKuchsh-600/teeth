package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"projectzybi/internal/domain"
)

// Баланс техника на дату $1:
//   - accrued     — все работы, принятые по эту дату включительно;
//   - accrued_due — работы, которые к этой дате уже должны быть оплачены:
//     для «сразу» — принятые раньше этой даты,
//     для «в конце месяца» — принятые раньше начала месяца этой даты;
//   - paid        — все оплаты по эту дату включительно.
//
// Логика срока оплаты дублирует domain.Billing.DueCutoff.
const technicianBalanceSelect = `
SELECT t.id, t.name, t.phone, t.note, t.billing, t.created_at,
       COALESCE((SELECT SUM(oi.quantity * oi.unit_price)
                   FROM order_items oi JOIN orders o ON o.id = oi.order_id
                  WHERE o.technician_id = t.id AND o.received_on <= $1::date), 0)::bigint AS accrued,
       COALESCE((SELECT SUM(oi.quantity * oi.unit_price)
                   FROM order_items oi JOIN orders o ON o.id = oi.order_id
                  WHERE o.technician_id = t.id
                    AND o.received_on < CASE WHEN t.billing = 'monthly'
                                             THEN date_trunc('month', $1::date)::date
                                             ELSE $1::date END), 0)::bigint AS accrued_due,
       COALESCE((SELECT SUM(p.amount) FROM payments p
                  WHERE p.technician_id = t.id AND p.paid_on <= $1::date), 0)::bigint AS paid
  FROM technicians t`

func scanBalance(row pgx.Row) (domain.TechnicianBalance, error) {
	var b domain.TechnicianBalance
	err := row.Scan(&b.ID, &b.Name, &b.Phone, &b.Note, &b.Billing, &b.CreatedAt,
		&b.Accrued, &b.AccruedDue, &b.Paid)
	return b, err
}

// ListTechnicians возвращает всех техников с балансом на дату asOf, по алфавиту.
func (s *Store) ListTechnicians(ctx context.Context, asOf time.Time) ([]domain.TechnicianBalance, error) {
	rows, err := s.pool.Query(ctx, technicianBalanceSelect+` ORDER BY lower(t.name)`, asOf)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []domain.TechnicianBalance
	for rows.Next() {
		b, err := scanBalance(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, b)
	}
	return list, rows.Err()
}

// GetTechnician возвращает техника с балансом на дату asOf.
func (s *Store) GetTechnician(ctx context.Context, id int64, asOf time.Time) (domain.TechnicianBalance, error) {
	b, err := scanBalance(s.pool.QueryRow(ctx, technicianBalanceSelect+` WHERE t.id = $2`, asOf, id))
	if isNoRows(err) {
		return b, domain.ErrNotFound
	}
	return b, err
}

// CreateTechnician добавляет техника и возвращает его id.
func (s *Store) CreateTechnician(ctx context.Context, t domain.Technician) (int64, error) {
	t.Normalize()
	if err := t.Validate(); err != nil {
		return 0, err
	}
	var id int64
	err := s.pool.QueryRow(ctx,
		`INSERT INTO technicians (name, phone, note, billing) VALUES ($1, $2, $3, $4) RETURNING id`,
		t.Name, t.Phone, t.Note, t.Billing).Scan(&id)
	if isUniqueViolation(err) {
		return 0, domain.Invalid("техник «%s» уже есть в списке", t.Name)
	}
	return id, err
}

// UpdateTechnician меняет данные техника.
func (s *Store) UpdateTechnician(ctx context.Context, t domain.Technician) error {
	t.Normalize()
	if err := t.Validate(); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx,
		`UPDATE technicians SET name = $2, phone = $3, note = $4, billing = $5 WHERE id = $1`,
		t.ID, t.Name, t.Phone, t.Note, t.Billing)
	if isUniqueViolation(err) {
		return domain.Invalid("техник «%s» уже есть в списке", t.Name)
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}
