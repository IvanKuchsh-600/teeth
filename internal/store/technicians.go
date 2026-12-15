package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"projectzybi/internal/domain"
)

// Баланс кабинета на дату $1 (работы и оплаты по эту дату включительно):
//   - accrued    — стоимость всех работ;
//   - paid       — все полученные деньги;
//   - unpaid     — недоплата по неоплаченным работам;
//   - unpaid_due — из них работы, срок оплаты которых прошёл:
//     для «сразу» — доставленные курьером раньше этой даты,
//     для «в конце месяца» — принятые раньше начала месяца этой даты;
//   - credit     — оплаты без привязки к работе (аванс).
//
// Логика срока оплаты дублирует domain.Billing.DueCutoff.
const technicianBalanceSelect = `
WITH ot AS (
    SELECT o.id, o.technician_id, o.received_on, o.deliver_on,
           COALESCE((SELECT SUM(oi.quantity * oi.unit_price)
                       FROM order_items oi WHERE oi.order_id = o.id), 0)::bigint AS total,
           COALESCE((SELECT SUM(p.amount)
                       FROM payments p WHERE p.order_id = o.id AND p.paid_on <= $1::date), 0)::bigint AS paid
      FROM orders o
     WHERE o.received_on <= $1::date
)
SELECT t.id, t.name, t.phone, t.note, t.billing, t.map_url, t.courier_id, COALESCE(c.name, ''), t.created_at,
       COALESCE((SELECT SUM(ot.total) FROM ot WHERE ot.technician_id = t.id), 0)::bigint AS accrued,
       COALESCE((SELECT SUM(p.amount) FROM payments p
                  WHERE p.technician_id = t.id AND p.paid_on <= $1::date), 0)::bigint AS paid,
       COALESCE((SELECT SUM(ot.total - ot.paid) FROM ot
                  WHERE ot.technician_id = t.id AND ot.paid < ot.total), 0)::bigint AS unpaid,
       COALESCE((SELECT SUM(ot.total - ot.paid) FROM ot
                  WHERE ot.technician_id = t.id AND ot.paid < ot.total
                    AND CASE WHEN t.billing = 'monthly'
                             THEN ot.received_on < date_trunc('month', $1::date)::date
                             ELSE ot.deliver_on < $1::date END), 0)::bigint AS unpaid_due,
       COALESCE((SELECT SUM(p.amount) FROM payments p
                  WHERE p.technician_id = t.id AND p.order_id IS NULL
                    AND p.paid_on <= $1::date), 0)::bigint AS credit
  FROM technicians t
  LEFT JOIN couriers c ON c.id = t.courier_id`

func scanBalance(row pgx.Row) (domain.TechnicianBalance, error) {
	var b domain.TechnicianBalance
	var courierID *int64
	err := row.Scan(&b.ID, &b.Name, &b.Phone, &b.Note, &b.Billing, &b.MapURL, &courierID, &b.CourierName, &b.CreatedAt,
		&b.Accrued, &b.Paid, &b.Unpaid, &b.UnpaidDue, &b.Credit)
	if courierID != nil {
		b.CourierID = *courierID
	}
	return b, err
}

// nullID превращает 0 в NULL для необязательных ссылок.
func nullID(id int64) *int64 {
	if id <= 0 {
		return nil
	}
	return &id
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
		`INSERT INTO technicians (name, phone, note, billing, courier_id, map_url) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		t.Name, t.Phone, t.Note, t.Billing, nullID(t.CourierID), t.MapURL).Scan(&id)
	if isUniqueViolation(err) {
		return 0, domain.Invalid("кабинет «%s» уже есть в списке", t.Name)
	}
	if isForeignKeyViolation(err) {
		return 0, domain.Invalid("курьер не найден")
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
		`UPDATE technicians SET name = $2, phone = $3, note = $4, billing = $5, courier_id = $6, map_url = $7 WHERE id = $1`,
		t.ID, t.Name, t.Phone, t.Note, t.Billing, nullID(t.CourierID), t.MapURL)
	if isUniqueViolation(err) {
		return domain.Invalid("кабинет «%s» уже есть в списке", t.Name)
	}
	if isForeignKeyViolation(err) {
		return domain.Invalid("курьер не найден")
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}
