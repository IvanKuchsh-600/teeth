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
	"sync/atomic"
	"time"

	"projectzybi/internal/auth"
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
	SetOrdersPaid(ctx context.Context, ids []int64, method domain.PaymentMethod, paidOn time.Time) error
	SetOrdersUnpaid(ctx context.Context, ids []int64) error
	DeleteOrder(ctx context.Context, id int64) error

	ListPayments(ctx context.Context, f domain.Filter) ([]domain.Payment, error)
	DeletePayment(ctx context.Context, id int64) error

	Summary(ctx context.Context, f domain.Filter) (domain.Summary, error)

	ListCouriers(ctx context.Context) ([]domain.CourierSummary, error)
	CreateCourier(ctx context.Context, c domain.Courier) (int64, error)
	UpdateCourier(ctx context.Context, c domain.Courier) error
	AssignCouriers(ctx context.Context, assign map[int64]int64) (int, error)

	Route(ctx context.Context, courierID int64, date time.Time) (domain.Route, error)
	SetStopMark(ctx context.Context, date time.Time, technicianID int64, mark *domain.StopMark) error
	SetDebtMarks(ctx context.Context, date time.Time, technicianID, orderID int64, method domain.PaymentMethod) error
	CloseRoute(ctx context.Context, courierID int64, date time.Time) (domain.Money, error)
	ReopenRoute(ctx context.Context, courierID int64, date time.Time) error
	MoveDeliveries(ctx context.Context, from, to time.Time) (int64, error)

	CountUsers(ctx context.Context) (int, error)
	CreateUser(ctx context.Context, u domain.User, passwordHash string) (int64, error)
	CreateFirstOwner(ctx context.Context, login, passwordHash string) (int64, error)
	UserByLogin(ctx context.Context, login string) (domain.User, string, error)
	UserPasswordHash(ctx context.Context, id int64) (string, error)
	ListUsers(ctx context.Context) ([]domain.User, error)
	SetPassword(ctx context.Context, id int64, passwordHash string) error
	SetUserActive(ctx context.Context, id int64, active bool) error
	CreateSession(ctx context.Context, tokenHash string, userID int64, expires time.Time) error
	UserBySession(ctx context.Context, tokenHash string) (domain.User, error)
	DeleteSession(ctx context.Context, tokenHash string) error
}

// Server — HTTP-обработчики CRM.
type Server struct {
	repo     Repository
	loc      *time.Location
	log      *slog.Logger
	pages    map[string]*template.Template // не исполняются: для каждого запроса делается копия
	limiter  *auth.Limiter
	hasUsers atomic.Bool // хотя бы один пользователь заведён (иначе — первая настройка)

	// TrustProxy — сайт работает за HTTPS-прокси (Caddy): адрес пользователя брать из X-Forwarded-For.
	TrustProxy bool
}

// NewServer подготавливает шаблоны страниц.
func NewServer(repo Repository, loc *time.Location, log *slog.Logger) (*Server, error) {
	s := &Server{repo: repo, loc: loc, log: log, pages: map[string]*template.Template{},
		limiter: auth.NewLimiter(5, 15*time.Minute)}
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
	mux.Handle("GET /static/", staticCache(http.FileServerFS(staticFS)))
	mux.HandleFunc("GET /healthz", s.healthz)
	// Приложение на телефоне (PWA): описание и service worker должны лежать в корне сайта.
	mux.HandleFunc("GET /manifest.webmanifest", serveStatic("static/manifest.webmanifest", "application/manifest+json"))
	mux.HandleFunc("GET /sw.js", serveStatic("static/sw.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/static/icons/favicon.svg", http.StatusMovedPermanently)
	})

	mux.HandleFunc("GET /setup", s.setupPage)
	mux.HandleFunc("POST /setup", s.setup)
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("POST /logout", s.logout)
	mux.HandleFunc("GET /account", s.account)
	mux.HandleFunc("POST /account/password", s.changePassword)
	mux.HandleFunc("GET /users", s.users)
	mux.HandleFunc("POST /users", s.createUser)
	mux.HandleFunc("POST /users/{id}/password", s.resetPassword)
	mux.HandleFunc("POST /users/{id}/active", s.setUserActive)
	mux.HandleFunc("GET /my", s.myRoute)

	mux.HandleFunc("GET /{$}", s.dashboard)

	mux.HandleFunc("GET /orders/new", s.newOrder)
	mux.HandleFunc("POST /orders", s.createOrder)
	mux.HandleFunc("POST /orders/payment", s.setOrdersPayment)
	mux.HandleFunc("POST /orders/{id}/delete", s.deleteOrder)

	mux.HandleFunc("GET /technicians", s.technicians)
	mux.HandleFunc("POST /technicians", s.createTechnician)
	mux.HandleFunc("GET /technicians/{id}", s.technician)
	mux.HandleFunc("POST /technicians/{id}/edit", s.updateTechnician)
	mux.HandleFunc("POST /payments/{id}/delete", s.deletePayment)

	mux.HandleFunc("GET /routes", s.routes)
	mux.HandleFunc("POST /routes/mark", s.setStopMark)
	mux.HandleFunc("POST /routes/debt", s.setDebtMark)
	mux.HandleFunc("POST /routes/close", s.closeRoute)
	mux.HandleFunc("POST /routes/reopen", s.reopenRoute)
	mux.HandleFunc("POST /routes/move", s.moveDeliveries)

	mux.HandleFunc("GET /couriers", s.couriers)
	mux.HandleFunc("POST /couriers", s.createCourier)
	mux.HandleFunc("POST /couriers/assign", s.assignCouriers)
	mux.HandleFunc("POST /couriers/{id}", s.updateCourier)

	mux.HandleFunc("GET /settings", s.settings)
	mux.HandleFunc("POST /settings/services/{id}", s.updateService)

	return s.recoverPanics(s.logRequests(s.authenticate(mux)))
}

// base — общие поля всех страниц.
type base struct {
	Title string
	Nav   string
}

// render рисует страницу. Шаблоны получают текущего пользователя через функцию me.
func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, page string, data any) {
	master, ok := s.pages[page]
	if !ok {
		s.log.Error("шаблон не найден", "page", page)
		http.Error(w, "Внутренняя ошибка", http.StatusInternalServerError)
		return
	}
	t, err := master.Clone()
	if err != nil {
		s.log.Error("ошибка шаблона", "page", page, "err", err)
		http.Error(w, "Внутренняя ошибка", http.StatusInternalServerError)
		return
	}
	me := currentUser(r)
	t.Funcs(template.FuncMap{"me": func() *domain.User { return me }})
	w.Header().Set("Cache-Control", "no-store")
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
		s.render(w, r, http.StatusBadRequest, "error.html", errorPage{base{"Ошибка", ""}, ve.Msg})
	case errors.Is(err, domain.ErrNotFound):
		s.render(w, r, http.StatusNotFound, "error.html", errorPage{base{"Не найдено", ""}, "Запись не найдена."})
	default:
		s.log.Error("ошибка запроса", "method", r.Method, "path", r.URL.Path, "err", err)
		s.render(w, r, http.StatusInternalServerError, "error.html",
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

// serveStatic отдаёт встроенный файл по фиксированному адресу (без кэша — чтобы обновления доходили сразу).
func serveStatic(name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := staticFS.ReadFile(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(data)
	}
}

// staticCache: файлы с ?v=версия кэшируются надолго (версия меняется при каждом обновлении),
// остальные — проверяются при каждом открытии.
func staticCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("v") != "" {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		next.ServeHTTP(w, r)
	})
}

// today — сегодняшняя дата в часовом поясе мастерской.
func (s *Server) today() time.Time { return domain.DateOf(time.Now().In(s.loc)) }
