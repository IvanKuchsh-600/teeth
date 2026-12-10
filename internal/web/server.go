// Package web — веб-интерфейс CRM (HTML-страницы на серверных шаблонах).
package web

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"projectzybi/internal/domain"
)

//go:embed templates/*.html
var templatesFS embed.FS

//go:embed static
var staticFS embed.FS

// Repository — всё, что веб-слою нужно от хранилища.
type Repository interface {
	Ping(ctx context.Context) error

	ListTechnicians(ctx context.Context, asOf time.Time) ([]domain.TechnicianBalance, error)
	GetTechnician(ctx context.Context, id int64, asOf time.Time) (domain.TechnicianBalance, error)
	CreateTechnician(ctx context.Context, t domain.Technician) (int64, error)
	UpdateTechnician(ctx context.Context, t domain.Technician) error

	ListServices(ctx context.Context, onlyActive bool) ([]domain.Service, error)
	UpdateService(ctx context.Context, id int64, price domain.Money, active bool) error

	CreateOrder(ctx context.Context, n domain.NewOrder) (int64, error)
	ListOrders(ctx context.Context, f domain.Filter) ([]domain.Order, error)
	UpdateOrderStatus(ctx context.Context, id int64, st domain.OrderStatus) error
	DeleteOrder(ctx context.Context, id int64) error

	CreatePayment(ctx context.Context, p domain.NewPayment) (int64, error)
	ListPayments(ctx context.Context, f domain.Filter) ([]domain.Payment, error)
	DeletePayment(ctx context.Context, id int64) error

	Summary(ctx context.Context, f domain.Filter) (domain.Summary, error)
}

// Server — HTTP-обработчики CRM.
type Server struct {
	repo  Repository
	loc   *time.Location
	log   *slog.Logger
	pages map[string]*template.Template
}

// NewServer подготавливает шаблоны страниц.
func NewServer(repo Repository, loc *time.Location, log *slog.Logger) (*Server, error) {
	s := &Server{repo: repo, loc: loc, log: log, pages: map[string]*template.Template{}}
	pages, err := fs.Glob(templatesFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	for _, p := range pages {
		name := strings.TrimPrefix(p, "templates/")
		if name == "layout.html" {
			continue
		}
		t, err := template.New(name).Funcs(templateFuncs).ParseFS(templatesFS, "templates/layout.html", p)
		if err != nil {
			return nil, err
		}
		s.pages[name] = t
	}
	return s, nil
}

// Handler возвращает маршрутизатор со всеми страницами.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.FileServerFS(staticFS))
	mux.HandleFunc("GET /healthz", s.healthz)

	mux.HandleFunc("GET /{$}", s.dashboard)

	mux.HandleFunc("GET /orders/new", s.newOrder)
	mux.HandleFunc("POST /orders", s.createOrder)
	mux.HandleFunc("POST /orders/{id}/status", s.orderStatus)
	mux.HandleFunc("POST /orders/{id}/delete", s.deleteOrder)

	mux.HandleFunc("GET /technicians", s.technicians)
	mux.HandleFunc("POST /technicians", s.createTechnician)
	mux.HandleFunc("GET /technicians/{id}", s.technician)
	mux.HandleFunc("POST /technicians/{id}/edit", s.updateTechnician)
	mux.HandleFunc("POST /technicians/{id}/payments", s.createPayment)
	mux.HandleFunc("POST /payments/{id}/delete", s.deletePayment)

	mux.HandleFunc("GET /settings", s.settings)
	mux.HandleFunc("POST /settings/services/{id}", s.updateService)

	return s.recoverPanics(s.logRequests(mux))
}

// base — общие поля всех страниц.
type base struct {
	Title string
	Nav   string
}

func (s *Server) render(w http.ResponseWriter, status int, page string, data any) {
	t, ok := s.pages[page]
	if !ok {
		s.log.Error("шаблон не найден", "page", page)
		http.Error(w, "Внутренняя ошибка", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", data); err != nil {
		s.log.Error("ошибка шаблона", "page", page, "err", err)
		http.Error(w, "Внутренняя ошибка", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

type errorPage struct {
	base
	Message string
}

// fail показывает ошибку: понятную для ошибок ввода, общую — для остальных.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var ve *domain.ValidationError
	switch {
	case errors.As(err, &ve):
		s.render(w, http.StatusBadRequest, "error.html", errorPage{base{"Ошибка", ""}, ve.Msg})
	case errors.Is(err, domain.ErrNotFound):
		s.render(w, http.StatusNotFound, "error.html", errorPage{base{"Не найдено", ""}, "Запись не найдена."})
	default:
		s.log.Error("ошибка запроса", "method", r.Method, "path", r.URL.Path, "err", err)
		s.render(w, http.StatusInternalServerError, "error.html",
			errorPage{base{"Ошибка", ""}, "Что-то пошло не так. Попробуйте ещё раз."})
	}
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.repo.Ping(ctx); err != nil {
		http.Error(w, "db unavailable", http.StatusServiceUnavailable)
		return
	}
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		if r.URL.Path != "/healthz" && !strings.HasPrefix(r.URL.Path, "/static/") {
			s.log.Info("запрос", "method", r.Method, "path", r.URL.Path, "dur", time.Since(start).Round(time.Millisecond))
		}
	})
}

func (s *Server) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				s.log.Error("panic", "path", r.URL.Path, "value", v)
				http.Error(w, "Внутренняя ошибка", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// today — сегодняшняя дата в часовом поясе мастерской.
func (s *Server) today() time.Time { return domain.DateOf(time.Now().In(s.loc)) }
