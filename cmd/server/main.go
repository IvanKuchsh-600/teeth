// Точка входа CRM: читает настройки, подключается к БД, применяет миграции и запускает веб-сервер.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // часовые пояса внутри бинарника, чтобы не зависеть от образа

	"projectzybi/internal/config"
	"projectzybi/internal/domain"
	"projectzybi/internal/store"
	"projectzybi/internal/web"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("приложение остановлено с ошибкой", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer st.Close()

	if err := st.Migrate(ctx); err != nil {
		return err
	}
	log.Info("миграции применены")

	srv, err := web.NewServer(st, cfg.Location, log)
	if err != nil {
		return err
	}
	srv.TrustProxy = cfg.TrustProxy

	httpSrv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go runJobs(ctx, st, cfg, log)

	errCh := make(chan error, 1)
	go func() {
		log.Info("сервер запущен", "addr", cfg.HTTPAddr, "timezone", cfg.Location.String())
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	log.Info("остановка сервера…")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return httpSrv.Shutdown(shutdownCtx)
}

// runJobs раз в минуту закрывает забытые маршруты и чистит просроченные сессии.
func runJobs(ctx context.Context, st *store.Store, cfg config.Config, log *slog.Logger) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		now := time.Now().In(cfg.Location)
		// Прошлые дни закрываются сразу, сегодняшний — после AUTO_CLOSE_HOUR.
		upTo := domain.DateOf(now).AddDate(0, 0, -1)
		if now.Hour() >= cfg.AutoCloseHour {
			upTo = domain.DateOf(now)
		}
		if n, err := st.AutoCloseRoutes(ctx, upTo); err != nil {
			if ctx.Err() == nil {
				log.Error("автозакрытие маршрутов", "err", err)
			}
		} else if n > 0 {
			log.Info("маршруты закрыты автоматически", "count", n)
		}
		if _, err := st.DeleteExpiredSessions(ctx); err != nil && ctx.Err() == nil {
			log.Error("очистка сессий", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
