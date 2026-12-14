package store

import (
	"context"
	"errors"
	"time"

	"projectzybi/internal/domain"
)

// AutoCloseRoutes закрывает незакрытые маршруты по дням до upTo включительно,
// начиная с дня включения автозакрытия. Закрываются только дни, где были работы
// для развоза или отметки курьера. Маршруты, у которых отменяли завершение, не трогает. Возвращает число закрытых маршрутов.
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
		    UNION
		    SELECT t.courier_id, m.route_date
		      FROM route_debt_marks m JOIN technicians t ON t.id = m.technician_id
		     WHERE t.courier_id IS NOT NULL
		)
		SELECT DISTINCT d.courier_id, d.day
		  FROM days d, since
		 WHERE d.day >= since.from_day AND d.day <= $1::date
		   AND NOT EXISTS (SELECT 1 FROM routes r WHERE r.courier_id = d.courier_id AND r.route_date = d.day)
		   AND NOT EXISTS (SELECT 1 FROM route_reopens x WHERE x.courier_id = d.courier_id AND x.route_date = d.day)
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
