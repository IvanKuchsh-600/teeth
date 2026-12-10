package store

import (
	"context"

	"projectzybi/internal/domain"
)

// ListServices возвращает виды работ (только активные, если onlyActive).
func (s *Store) ListServices(ctx context.Context, onlyActive bool) ([]domain.Service, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, code, name, unit_price, active FROM services
		  WHERE active OR NOT $1 ORDER BY id`, onlyActive)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []domain.Service
	for rows.Next() {
		var sv domain.Service
		if err := rows.Scan(&sv.ID, &sv.Code, &sv.Name, &sv.UnitPrice, &sv.Active); err != nil {
			return nil, err
		}
		list = append(list, sv)
	}
	return list, rows.Err()
}

// UpdateService меняет цену и активность вида работ.
// Уже принятые работы не меняются: у них сохранена цена на момент приёма.
func (s *Store) UpdateService(ctx context.Context, id int64, price domain.Money, active bool) error {
	if price < 0 || price > 10_000_000 {
		return domain.Invalid("неверная цена")
	}
	tag, err := s.pool.Exec(ctx,
		`UPDATE services SET unit_price = $2, active = $3 WHERE id = $1`, id, price, active)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}
