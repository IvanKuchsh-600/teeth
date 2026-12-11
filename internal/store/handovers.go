package store

import (
	"context"
	"errors"
	"time"

	"projectzybi/internal/domain"
)

// CourierCash — наличные на руках у курьера: получено наличными по маршрутам минус сдано.
func (s *Store) CourierCash(ctx context.Context, courierID int64) (domain.Money, error) {
	var m domain.Money
	err := s.pool.QueryRow(ctx, courierCashSQL+` WHERE c.id = $1`, courierID).Scan(&m)
	if isNoRows(err) {
		return 0, domain.ErrNotFound
	}
	return m, err
}

const courierCashSQL = `
SELECT (COALESCE((SELECT SUM(p.amount) FROM payments p
                   WHERE p.courier_id = c.id AND p.method = 'cash' AND p.route_date IS NOT NULL), 0)
      - COALESCE((SELECT SUM(h.amount) FROM cash_handovers h WHERE h.courier_id = c.id), 0))::bigint
  FROM couriers c`

// CreateHandover записывает, что курьер сдал наличные владельцу.
func (s *Store) CreateHandover(ctx context.Context, h domain.Handover) (int64, error) {
	if err := h.Validate(); err != nil {
		return 0, err
	}
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO cash_handovers (courier_id, amount, handed_on, note) VALUES ($1, $2, $3, $4) RETURNING id`,
		h.CourierID, h.Amount, h.HandedOn, h.Note).Scan(&id)
	if isForeignKeyViolation(err) {
		return 0, domain.Invalid("курьер не найден")
	}
	return id, err
}

// ListHandovers — последние сдачи денег (courierID 0 — всех курьеров).
func (s *Store) ListHandovers(ctx context.Context, courierID int64, limit int) ([]domain.Handover, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT h.id, h.courier_id, c.name, h.amount, h.handed_on, h.note
		  FROM cash_handovers h JOIN couriers c ON c.id = h.courier_id
		 WHERE $1::bigint = 0 OR h.courier_id = $1::bigint
		 ORDER BY h.handed_on DESC, h.id DESC
		 LIMIT $2`, courierID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []domain.Handover
	for rows.Next() {
		var h domain.Handover
		if err := rows.Scan(&h.ID, &h.CourierID, &h.CourierName, &h.Amount, &h.HandedOn, &h.Note); err != nil {
			return nil, err
		}
		list = append(list, h)
	}
	return list, rows.Err()
}

// DeleteHandover удаляет ошибочную запись о сдаче денег.
func (s *Store) DeleteHandover(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM cash_handovers WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// AutoCloseRoutes закрывает незакрытые маршруты по дням до upTo включительно,
// начиная с дня включения автозакрытия. Закрываются только дни, где были работы
// для развоза или отметки курьера. Возвращает число закрытых маршрутов.
func (s *Store) AutoCloseRoutes(ctx context.Context, upTo time.Time) (int, error) {
	rows, err := s.pool.Query(ctx, `
		WITH since AS (
		    SELECT COALESCE((SELECT value::date FROM app_meta WHERE key = 'autoclose_from'), $1::date) AS from_day
		), days AS (
		    SELECT t.courier_id, o.deliver_on AS day
		      FROM orders o JOIN technicians t ON t.id = o.technician_id
		     WHERE t.courier_id IS NOT NULL
		    UNION
		    SELECT t.courier_id, m.route_date
		      FROM route_marks m JOIN technicians t ON t.id = m.technician_id
		     WHERE t.courier_id IS NOT NULL
		)
		SELECT DISTINCT d.courier_id, d.day
		  FROM days d, since
		 WHERE d.day >= since.from_day AND d.day <= $1::date
		   AND NOT EXISTS (SELECT 1 FROM routes r WHERE r.courier_id = d.courier_id AND r.route_date = d.day)
		 ORDER BY d.day, d.courier_id`, upTo)
	if err != nil {
		return 0, err
	}
	type pending struct {
		courierID int64
		day       time.Time
	}
	var list []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.courierID, &p.day); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	closed := 0
	for _, p := range list {
		if _, err := s.CloseRoute(ctx, p.courierID, p.day); err != nil {
			var ve *domain.ValidationError
			if errors.As(err, &ve) { // уже закрыт вручную
				continue
			}
			return closed, err
		}
		closed++
	}
	return closed, nil
}
