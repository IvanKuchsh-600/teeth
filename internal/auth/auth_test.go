package auth

import (
	"testing"
	"time"
)

func TestPassword(t *testing.T) {
	h, err := HashPassword("secret1")
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(h, "secret1") || CheckPassword(h, "secret2") {
		t.Error("проверка пароля работает неверно")
	}
}

func TestToken(t *testing.T) {
	tok, hash, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if tok == "" || hash != HashToken(tok) || hash == tok {
		t.Error("неверный токен или хеш")
	}
	tok2, _, _ := NewToken()
	if tok == tok2 {
		t.Error("токены должны быть случайными")
	}
}

func TestLimiter(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	l := NewLimiter(3, 15*time.Minute)
	l.now = func() time.Time { return now }
	for i := 0; i < 2; i++ {
		l.Fail("k")
	}
	if b, _ := l.Blocked("k"); b {
		t.Fatal("2 неудачи — ещё не блок")
	}
	l.Fail("k")
	if b, _ := l.Blocked("k"); !b {
		t.Fatal("3 неудачи — блок")
	}
	now = now.Add(16 * time.Minute)
	if b, _ := l.Blocked("k"); b {
		t.Fatal("блок должен закончиться")
	}
	l.Fail("x")
	l.Reset("x")
	if b, _ := l.Blocked("x"); b {
		t.Fatal("после сброса блока нет")
	}
}
