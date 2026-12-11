package store

import (
	"context"

	"projectzybi/internal/domain"
)

// ListCouriers возвращает курьеров с числом их кабинетов: сначала активные.
func (s *Store) ListCouriers(ctx context.Context) ([]domain.CourierSummary, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.name, c.active,
		       (SELECT COUNT(*) FROM technicians t WHERE t.courier_id = c.id)::int
		  FROM couriers c
		 ORDER BY NOT c.active, c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []domain.CourierSummary
	for rows.Next() {
		var c domain.CourierSummary
		if err := rows.Scan(&c.ID, &c.Name, &c.Active, &c.Cabinets); err != nil {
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
