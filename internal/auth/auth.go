// Package auth — пароли, токены сессий и защита входа от подбора.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// SessionTTL — сколько живёт вход («запомнить на 30 дней»).
const SessionTTL = 30 * 24 * time.Hour

// HashPassword возвращает bcrypt-хеш пароля.
func HashPassword(password string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(h), err
}

// CheckPassword сравнивает пароль с хешем.
func CheckPassword(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// dummyHash — для сравнения, когда логин не найден (чтобы время ответа не выдавало логины).
var dummyHash, _ = HashPassword("not-a-real-password")

// CheckMissing тратит столько же времени, сколько проверка настоящего пароля.
func CheckMissing(password string) { _ = CheckPassword(dummyHash, password) }

// NewToken создаёт случайный токен сессии (в cookie) и его хеш (в базе).
func NewToken() (token, hash string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, HashToken(token), nil
}

// HashToken — хеш токена для поиска сессии в базе.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Limiter ограничивает неудачные попытки входа по ключу (IP + логин).
type Limiter struct {
	mu      sync.Mutex
	max     int
	window  time.Duration
	entries map[string]*attempts
	now     func() time.Time
}

type attempts struct {
	fails        int
	first        time.Time
	blockedUntil time.Time
}

// NewLimiter: после max неудач за window ключ блокируется на window.
func NewLimiter(max int, window time.Duration) *Limiter {
	return &Limiter{max: max, window: window, entries: map[string]*attempts{}, now: time.Now}
}

// Blocked сообщает, заблокирован ли ключ, и на сколько ещё.
func (l *Limiter) Blocked(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[key]
	if !ok {
		return false, 0
	}
	if left := e.blockedUntil.Sub(l.now()); left > 0 {
		return true, left
	}
	return false, 0
}

// Fail записывает неудачную попытку.
func (l *Limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.cleanup(now)
	e, ok := l.entries[key]
	if !ok || now.Sub(e.first) > l.window {
		e = &attempts{first: now}
		l.entries[key] = e
	}
	e.fails++
	if e.fails >= l.max {
		e.blockedUntil = now.Add(l.window)
	}
}

// Reset очищает ключ после успешного входа.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

func (l *Limiter) cleanup(now time.Time) {
	if len(l.entries) < 1000 {
		return
	}
	for k, e := range l.entries {
		if now.Sub(e.first) > l.window && now.After(e.blockedUntil) {
			delete(l.entries, k)
		}
	}
}
