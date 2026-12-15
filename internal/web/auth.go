package web

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"projectzybi/internal/auth"
	"projectzybi/internal/domain"
)

const sessionCookie = "zybi_session"

type ctxKey int

const userKey ctxKey = 1

// currentUser — вошедший пользователь (nil — не вошёл).
func currentUser(r *http.Request) *domain.User {
	u, _ := r.Context().Value(userKey).(*domain.User)
	return u
}

// courierAllowed — что можно курьеру (метод + путь).
var courierAllowed = map[string]bool{
	"GET /my":                true,
	"POST /routes/mark":      true,
	"POST /routes/debt":      true,
	"POST /routes/close":     true,
	"POST /routes/reopen":    true,
	"POST /logout":           true,
	"GET /account":           true,
	"POST /account/password": true,
}

// authenticate пускает на страницы только вошедших пользователей и проверяет права.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if path == "/healthz" || strings.HasPrefix(path, "/static/") ||
			path == "/manifest.webmanifest" || path == "/sw.js" || path == "/favicon.ico" {
			next.ServeHTTP(w, r)
			return
		}
		// Защита от подделки запросов с чужих сайтов.
		if r.Method == http.MethodPost && !sameOrigin(r) {
			http.Error(w, "Запрос отклонён: неверный источник", http.StatusForbidden)
			return
		}

		hasUsers, err := s.usersExist(r.Context())
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if !hasUsers {
			if path == "/setup" {
				next.ServeHTTP(w, r)
				return
			}
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}
		if path == "/setup" {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}

		user, err := s.sessionUser(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if path == "/login" {
			if user != nil {
				http.Redirect(w, r, homeFor(user), http.StatusSeeOther)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if user == nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), userKey, user))

		if user.IsCourier() && !courierAllowed[r.Method+" "+path] {
			if r.Method == http.MethodGet && path == "/" {
				http.Redirect(w, r, "/my", http.StatusSeeOther)
				return
			}
			s.forbidden(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) forbidden(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusForbidden, "error.html",
		errorPage{base{"Нет доступа", ""}, "У вас нет доступа к этой странице."})
}

// usersExist — заведён ли хотя бы один пользователь (после первого «да» не спрашивает базу).
func (s *Server) usersExist(ctx context.Context) (bool, error) {
	if s.hasUsers.Load() {
		return true, nil
	}
	n, err := s.repo.CountUsers(ctx)
	if err != nil {
		return false, err
	}
	if n > 0 {
		s.hasUsers.Store(true)
	}
	return n > 0, nil
}

// sessionUser читает пользователя по cookie сессии.
func (s *Server) sessionUser(r *http.Request) (*domain.User, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return nil, nil
	}
	u, err := s.repo.UserBySession(r.Context(), auth.HashToken(c.Value))
	if errors.Is(err, domain.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// sameOrigin проверяет, что POST пришёл с этого же сайта (по Origin или Referer).
func sameOrigin(r *http.Request) bool {
	src := r.Header.Get("Origin")
	if src == "" {
		src = r.Header.Get("Referer")
	}
	if src == "" {
		return true // не браузер; cookie SameSite=Lax всё равно не уходят с чужих сайтов
	}
	u, err := url.Parse(src)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// startSession создаёт сессию и ставит cookie на 30 дней.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	token, hash, err := auth.NewToken()
	if err != nil {
		return err
	}
	expires := time.Now().Add(auth.SessionTTL)
	if err := s.repo.CreateSession(r.Context(), hash, userID, expires); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		MaxAge:   int(auth.SessionTTL / time.Second),
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode,
	})
}

func homeFor(u *domain.User) string {
	if u.IsCourier() {
		return "/my"
	}
	return "/"
}

// clientIP — адрес пользователя. За HTTPS-прокси (Caddy) настоящий адрес — последний
// в X-Forwarded-For (его дописывает сам прокси); верим ему, только если включён TrustProxy.
func (s *Server) clientIP(r *http.Request) string {
	if s.TrustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if ip := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(ip) != nil {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// ---------- Первая настройка ----------

type authPage struct {
	base
	Login string
	Error string
}

func (s *Server) setupPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "setup.html", authPage{base: base{"Первый запуск", ""}})
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	login := domain.NormalizeLogin(r.PostFormValue("login"))
	password := r.PostFormValue("password")
	page := authPage{base: base{"Первый запуск", ""}, Login: login}
	showErr := func(msg string) {
		page.Error = msg
		s.render(w, r, http.StatusBadRequest, "setup.html", page)
	}
	if err := domain.ValidateLogin(login); err != nil {
		showErr(err.Error())
		return
	}
	if err := domain.ValidatePassword(password); err != nil {
		showErr(err.Error())
		return
	}
	if password != r.PostFormValue("password2") {
		showErr("пароли не совпадают")
		return
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	id, err := s.repo.CreateFirstOwner(r.Context(), login, hash)
	var ve *domain.ValidationError
	if errors.As(err, &ve) {
		showErr(ve.Msg)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.hasUsers.Store(true)
	if err := s.startSession(w, r, id); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/users", http.StatusSeeOther)
}

// ---------- Вход и выход ----------

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "login.html", authPage{base: base{"Вход", ""}})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	login := domain.NormalizeLogin(r.PostFormValue("login"))
	password := r.PostFormValue("password")
	page := authPage{base: base{"Вход", ""}, Login: login}
	key := s.clientIP(r) + "|" + login

	if blocked, left := s.limiter.Blocked(key); blocked {
		page.Error = fmt.Sprintf("Слишком много неудачных попыток. Попробуйте через %d мин.", int(left.Minutes())+1)
		s.render(w, r, http.StatusTooManyRequests, "login.html", page)
		return
	}
	user, hash, err := s.repo.UserByLogin(r.Context(), login)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	ok := false
	if err == nil {
		ok = auth.CheckPassword(hash, password) && user.Active
	} else {
		auth.CheckMissing(password)
	}
	if !ok {
		s.limiter.Fail(key)
		s.log.Warn("неудачный вход", "login", login, "ip", s.clientIP(r))
		page.Error = "Неверный логин или пароль."
		s.render(w, r, http.StatusUnauthorized, "login.html", page)
		return
	}
	s.limiter.Reset(key)
	if err := s.startSession(w, r, user.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, homeFor(&user), http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		if err := s.repo.DeleteSession(r.Context(), auth.HashToken(c.Value)); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	clearSessionCookie(w, r)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// ---------- Мой аккаунт ----------

type accountPage struct {
	base
	Saved bool
	Error string
}

func (s *Server) account(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "account.html",
		accountPage{base: base{"Мой аккаунт", "account"}, Saved: r.URL.Query().Get("saved") != ""})
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	me := currentUser(r)
	page := accountPage{base: base{"Мой аккаунт", "account"}}
	showErr := func(msg string) {
		page.Error = msg
		s.render(w, r, http.StatusBadRequest, "account.html", page)
	}
	hash, err := s.repo.UserPasswordHash(r.Context(), me.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !auth.CheckPassword(hash, r.PostFormValue("old")) {
		showErr("Текущий пароль введён неверно.")
		return
	}
	password := r.PostFormValue("password")
	if err := domain.ValidatePassword(password); err != nil {
		showErr(err.Error())
		return
	}
	if password != r.PostFormValue("password2") {
		showErr("Новые пароли не совпадают.")
		return
	}
	if err := s.setPasswordAndRelogin(w, r, me.ID, password); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/account?saved=1", http.StatusSeeOther)
}

// setPasswordAndRelogin меняет пароль (все входы пользователя завершаются);
// если это свой пароль — сразу входит заново на этом устройстве.
func (s *Server) setPasswordAndRelogin(w http.ResponseWriter, r *http.Request, userID int64, password string) error {
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	if err := s.repo.SetPassword(r.Context(), userID, hash); err != nil {
		return err
	}
	if me := currentUser(r); me != nil && me.ID == userID {
		return s.startSession(w, r, userID)
	}
	return nil
}

// ---------- Пользователи (только владелец) ----------

type usersPage struct {
	base
	Users    []domain.User
	Couriers []domain.CourierSummary
	Roles    []domain.Role
	Message  string
	Error    string
	Form     domain.User
}

func (s *Server) renderUsers(w http.ResponseWriter, r *http.Request, status int, page usersPage) {
	var err error
	if page.Users, err = s.repo.ListUsers(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	if page.Couriers, err = s.repo.ListCouriers(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	page.base = base{"Пользователи", "users"}
	page.Roles = []domain.Role{domain.RoleCourier, domain.RoleOwner}
	if page.Form.Role == "" {
		page.Form.Role = domain.RoleCourier
	}
	s.render(w, r, status, "users.html", page)
}

func (s *Server) users(w http.ResponseWriter, r *http.Request) {
	s.renderUsers(w, r, http.StatusOK, usersPage{Message: r.URL.Query().Get("msg")})
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	courierID, _ := strconv.ParseInt(r.PostFormValue("courier_id"), 10, 64)
	u := domain.User{
		Login:     domain.NormalizeLogin(r.PostFormValue("login")),
		Role:      domain.Role(r.PostFormValue("role")),
		CourierID: courierID,
	}
	password := r.PostFormValue("password")
	showErr := func(msg string) {
		s.renderUsers(w, r, http.StatusBadRequest, usersPage{Error: msg, Form: u})
	}
	if err := u.Validate(); err != nil {
		showErr(err.Error())
		return
	}
	if err := domain.ValidatePassword(password); err != nil {
		showErr(err.Error())
		return
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.repo.CreateUser(r.Context(), u, hash); err != nil {
		var ve *domain.ValidationError
		if errors.As(err, &ve) {
			showErr(ve.Msg)
			return
		}
		s.fail(w, r, err)
		return
	}
	msg := fmt.Sprintf("Пользователь «%s» создан. Передайте ему логин и пароль.", u.Login)
	http.Redirect(w, r, "/users?msg="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	password := r.PostFormValue("password")
	if err := domain.ValidatePassword(password); err != nil {
		s.renderUsers(w, r, http.StatusBadRequest, usersPage{Error: err.Error()})
		return
	}
	if err := s.setPasswordAndRelogin(w, r, id, password); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/users?msg="+url.QueryEscape("Пароль изменён. Старые входы этого пользователя завершены."), http.StatusSeeOther)
}

func (s *Server) setUserActive(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	active := r.PostFormValue("active") == "1"
	if !active && id == currentUser(r).ID {
		s.renderUsers(w, r, http.StatusBadRequest, usersPage{Error: "Нельзя отключить самого себя."})
		return
	}
	if err := s.repo.SetUserActive(r.Context(), id, active); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/users", http.StatusSeeOther)
}
