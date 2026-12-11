package store

import (
	"context"
	"time"

	"projectzybi/internal/domain"
)

const userSelect = `
SELECT u.id, u.login, u.role, COALESCE(u.courier_id, 0), COALESCE(c.name, ''), u.active, u.created_at
  FROM users u LEFT JOIN couriers c ON c.id = u.courier_id`

func scanUser(row interface{ Scan(...any) error }, u *domain.User) error {
	return row.Scan(&u.ID, &u.Login, &u.Role, &u.CourierID, &u.CourierName, &u.Active, &u.CreatedAt)
}

// CountUsers — сколько пользователей заведено (0 — нужна первая настройка).
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// CreateUser добавляет пользователя с уже посчитанным хешем пароля.
func (s *Store) CreateUser(ctx context.Context, u domain.User, passwordHash string) (int64, error) {
	u.Login = domain.NormalizeLogin(u.Login)
	if err := u.Validate(); err != nil {
		return 0, err
	}
	if u.Role == domain.RoleOwner {
		u.CourierID = 0
	}
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO users (login, password_hash, role, courier_id) VALUES ($1, $2, $3, $4) RETURNING id`,
		u.Login, passwordHash, u.Role, nullID(u.CourierID)).Scan(&id)
	switch {
	case isUniqueViolation(err):
		return 0, domain.Invalid("такой логин уже есть")
	case isForeignKeyViolation(err):
		return 0, domain.Invalid("курьер не найден")
	}
	return id, err
}

// CreateFirstOwner создаёт первого владельца, только если пользователей ещё нет.
func (s *Store) CreateFirstOwner(ctx context.Context, login, passwordHash string) (int64, error) {
	u := domain.User{Login: domain.NormalizeLogin(login), Role: domain.RoleOwner}
	if err := u.Validate(); err != nil {
		return 0, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, `LOCK TABLE users IN EXCLUSIVE MODE`); err != nil {
		return 0, err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return 0, err
	}
	if n > 0 {
		return 0, domain.Invalid("владелец уже создан — войдите со своим логином")
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO users (login, password_hash, role) VALUES ($1, $2, 'owner') RETURNING id`,
		u.Login, passwordHash).Scan(&id); err != nil {
		return 0, err
	}
	return id, tx.Commit(ctx)
}

// UserByLogin возвращает пользователя и хеш его пароля.
func (s *Store) UserByLogin(ctx context.Context, login string) (domain.User, string, error) {
	var u domain.User
	var hash string
	err := s.pool.QueryRow(ctx, `
		SELECT u.id, u.login, u.role, COALESCE(u.courier_id, 0), COALESCE(c.name, ''), u.active, u.created_at,
		       u.password_hash
		  FROM users u LEFT JOIN couriers c ON c.id = u.courier_id
		 WHERE lower(u.login) = $1`, domain.NormalizeLogin(login)).
		Scan(&u.ID, &u.Login, &u.Role, &u.CourierID, &u.CourierName, &u.Active, &u.CreatedAt, &hash)
	if isNoRows(err) {
		return u, "", domain.ErrNotFound
	}
	return u, hash, err
}

// UserPasswordHash — хеш пароля пользователя.
func (s *Store) UserPasswordHash(ctx context.Context, id int64) (string, error) {
	var hash string
	err := s.pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, id).Scan(&hash)
	if isNoRows(err) {
		return "", domain.ErrNotFound
	}
	return hash, err
}

// ListUsers — все пользователи: сначала владельцы.
func (s *Store) ListUsers(ctx context.Context) ([]domain.User, error) {
	rows, err := s.pool.Query(ctx, userSelect+` ORDER BY u.role DESC, NOT u.active, lower(u.login)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []domain.User
	for rows.Next() {
		var u domain.User
		if err := scanUser(rows, &u); err != nil {
			return nil, err
		}
		list = append(list, u)
	}
	return list, rows.Err()
}

// SetPassword меняет хеш пароля и завершает все сессии пользователя.
func (s *Store) SetPassword(ctx context.Context, id int64, passwordHash string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, id, passwordHash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	_, err = s.pool.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, id)
	return err
}

// SetUserActive включает или отключает пользователя; отключённого выкидывает из системы.
func (s *Store) SetUserActive(ctx context.Context, id int64, active bool) error {
	tag, err := s.pool.Exec(ctx, `UPDATE users SET active = $2 WHERE id = $1`, id, active)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	if !active {
		_, err = s.pool.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, id)
	}
	return err
}

// CreateSession сохраняет сессию (хеш токена).
func (s *Store) CreateSession(ctx context.Context, tokenHash string, userID int64, expires time.Time) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, $3)`,
		tokenHash, userID, expires)
	return err
}

// UserBySession возвращает активного пользователя по действующей сессии.
func (s *Store) UserBySession(ctx context.Context, tokenHash string) (domain.User, error) {
	var u domain.User
	err := scanUser(s.pool.QueryRow(ctx, userSelect+`
		JOIN sessions se ON se.user_id = u.id
		WHERE se.token_hash = $1 AND se.expires_at > now() AND u.active`, tokenHash), &u)
	if isNoRows(err) {
		return u, domain.ErrNotFound
	}
	return u, err
}

// DeleteSession завершает сессию (выход).
func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, tokenHash)
	return err
}

// DeleteExpiredSessions удаляет просроченные сессии.
func (s *Store) DeleteExpiredSessions(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= now()`)
	return tag.RowsAffected(), err
}
