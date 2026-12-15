// Package config читает настройки приложения из переменных окружения.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"
)

// Config — настройки приложения.
type Config struct {
	HTTPAddr    string
	DatabaseURL string
	Location    *time.Location
	// AutoCloseHour — в котором часу незакрытые маршруты дня закрываются сами (0–23).
	AutoCloseHour int
	// TrustProxy — приложение стоит за HTTPS-прокси (на сервере), см. web.Server.TrustProxy.
	TrustProxy bool
}

// Load читает настройки из окружения.
func Load() (Config, error) {
	cfg := Config{
		HTTPAddr:    getenv("HTTP_ADDR", ":8080"),
		DatabaseURL: os.Getenv("DATABASE_URL"),
	}
	if cfg.DatabaseURL == "" {
		return cfg, errors.New("не задана переменная DATABASE_URL")
	}
	tz := getenv("APP_TIMEZONE", "Asia/Almaty")
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return cfg, fmt.Errorf("неизвестный часовой пояс %q: %w", tz, err)
	}
	cfg.Location = loc
	hour, err := strconv.Atoi(getenv("AUTO_CLOSE_HOUR", "17"))
	if err != nil || hour < 0 || hour > 23 {
		return cfg, fmt.Errorf("AUTO_CLOSE_HOUR должен быть числом от 0 до 23")
	}
	cfg.AutoCloseHour = hour
	cfg.TrustProxy = os.Getenv("TRUST_PROXY") == "1"
	return cfg, nil
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
