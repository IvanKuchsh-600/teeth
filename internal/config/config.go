// Package config читает настройки приложения из переменных окружения.
package config

import (
	"errors"
	"fmt"
	"os"
	"time"
)

// Config — настройки приложения.
type Config struct {
	HTTPAddr    string
	DatabaseURL string
	Location    *time.Location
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
	return cfg, nil
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
