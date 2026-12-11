package store

import (
	"context"

	"projectzybi/internal/domain"
)

// ListCouriers возвращает курьеров с числом их кабинетов и наличными на руках: сначала активные.
func (s *Store) ListCouriers(ctx context.Context) ([]domain.CourierSummary, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.name, c.active,
		       (SELECT COUNT(*) FROM technicians t WHERE t.courier_id = c.id)::int,
		       (COALESCE((SELECT SUM(p.amount) FROM payments p
		                   WHERE p.courier_id = c.id AND p.method = 'cash' AND p.route_date IS NOT NULL), 0)
		      - COALESCE((SELECT SUM(h.amount) FROM cash_handovers h WHERE h.courier_id = c.id), 0))::bigint
		  FROM couriers c
		 ORDER BY NOT c.active, c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []domain.CourierSummary
	for rows.Next() {
		var c domain.CourierSummary
		if err := rows.Scan(&c.ID, &c.Name, &c.Active, &c.Cabinets, &c.CashOnHand); err != nil {
			return nil, err
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

// CreateCourier добавляет курьера.
func (s *Store) CreateCourier(ctx context.Context, c domain.Courier) (int64, error) {
	c.Normalize()
	if err := c.Validate(); err != nil {
		return 0, err
	}
	var id int64
	err := s.pool.QueryRow(ctx, `INSERT INTO couriers (name) VALUES ($1) RETURNING id`, c.Name).Scan(&id)
	return id, err
}

// AssignCouriers назначает курьеров кабинетам: кабинет → курьер (0 — без курьера).
// Меняются только кабинеты, у которых курьер действительно другой.
func (s *Store) AssignCouriers(ctx context.Context, assign map[int64]int64) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	changed := 0
	for techID, courierID := range assign {
		if techID <= 0 || courierID < 0 {
			return 0, domain.Invalid("неверные данные формы")
		}
		tag, err := tx.Exec(ctx,
			`UPDATE technicians SET courier_id = $2 WHERE id = $1 AND courier_id IS DISTINCT FROM $2::bigint`,
			techID, nullID(courierID))
		if isForeignKeyViolation(err) {
			return 0, domain.Invalid("курьер не найден")
		}
		if err != nil {
			return 0, err
		}
		changed += int(tag.RowsAffected())
	}
	return changed, tx.Commit(ctx)
}

// UpdateCourier меняет имя и активность курьера.
func (s *Store) UpdateCourier(ctx context.Context, c domain.Courier) error {
	c.Normalize()
	if err := c.Validate(); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE couriers SET name = $2, active = $3 WHERE id = $1`, c.ID, c.Name, c.Active)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}
