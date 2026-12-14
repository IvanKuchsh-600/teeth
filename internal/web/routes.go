package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"projectzybi/internal/domain"
)

// ---------- Развоз ----------

type routesPage struct {
	base
	Date       time.Time
	Prev, Next time.Time
	IsToday    bool
	IsWeekend  bool
	CanClose   bool // маршрут можно закрыть: день наступил
	Routes     []domain.Route
	Unassigned []domain.Order // работы на этот день у кабинетов без курьера
	Moved      string         // сообщение о переносе
	Return     string
}

// routeDate читает ?date=, по умолчанию — ближайший день развоза.
func (s *Server) routeDate(r *http.Request, field string) (time.Time, error) {
	if v := r.FormValue(field); v != "" {
		return domain.ParseDate(v)
	}
	return domain.RouteDay(s.today()), nil
}

func (s *Server) routes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	date, err := s.routeDate(r, "date")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	couriers, err := s.repo.ListCouriers(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page := routesPage{
		base:      base{"Развоз", "routes"},
		Date:      date,
		Prev:      domain.PrevWorkday(date),
		Next:      domain.NextWorkday(date),
		IsToday:   date.Equal(s.today()),
		IsWeekend: domain.IsWeekend(date),
		CanClose:  !date.After(s.today()),
		Moved:     r.URL.Query().Get("moved"),
		Return:    "/routes?date=" + date.Format(domain.DateLayout),
	}
	for _, c := range couriers {
		if !c.Active {
			continue
		}
		route, err := s.repo.Route(ctx, c.ID, date)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		route.ClosedAt = route.ClosedAt.In(s.loc)
		page.Routes = append(page.Routes, route)
	}
	f := domain.AllTime()
	f.DeliverOn = date
	f.NoCourier = true
	unassigned, err := s.repo.ListOrders(ctx, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	seen := map[int64]bool{} // по одному разу на кабинет
	for _, o := range unassigned {
		if !seen[o.TechnicianID] {
			seen[o.TechnicianID] = true
			page.Unassigned = append(page.Unassigned, o)
		}
	}
	s.render(w, r, http.StatusOK, "routes.html", page)
}

func (s *Server) setStopMark(w http.ResponseWriter, r *http.Request) {
	date, err := domain.ParseDate(r.PostFormValue("date"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	techID, err := strconv.ParseInt(r.PostFormValue("technician_id"), 10, 64)
	if err != nil || techID <= 0 {
		s.fail(w, r, domain.Invalid("не указан кабинет"))
		return
	}

	if !s.canMarkCabinet(w, r, techID) {
		return
	}

	var mark *domain.StopMark
	switch kind := r.PostFormValue("kind"); kind {
	case "reset":
		mark = nil // убрать отметку: действует отметка по умолчанию
	case string(domain.MarkCash), string(domain.MarkKaspi), string(domain.MarkNotPaid):
		mark = &domain.StopMark{Kind: domain.StopMarkKind(kind)}
	case string(domain.MarkPartial):
		amount, err := parseMoney(r.PostFormValue("amount"))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		mark = &domain.StopMark{
			Kind:   domain.MarkPartial,
			Amount: amount,
			Method: domain.PaymentMethod(r.PostFormValue("method")),
		}
	default:
		s.fail(w, r, domain.Invalid("неизвестная отметка"))
		return
	}
	if err := s.repo.SetStopMark(r.Context(), date, techID, mark); err != nil {
		s.fail(w, r, err)
		return
	}
	back := safeReturn(r.PostFormValue("return"), s.routesURL(r, date))
	http.Redirect(w, r, fmt.Sprintf("%s#stop-%d", back, techID), http.StatusSeeOther)
}

// canMarkCabinet — курьер отмечает только свои кабинеты (владелец — любые).
// При отказе сам показывает ошибку.
func (s *Server) canMarkCabinet(w http.ResponseWriter, r *http.Request, techID int64) bool {
	me := currentUser(r)
	if !me.IsCourier() {
		return true
	}
	t, err := s.repo.GetTechnician(r.Context(), techID, s.today())
	if err != nil {
		s.fail(w, r, err)
		return false
	}
	if me.CourierID == 0 || t.CourierID != me.CourierID {
		s.forbidden(w, r)
		return false
	}
	return true
}

// setDebtMark отмечает старый долг (или все долги кабинета) оплаченным курьеру либо снимает отметку.
func (s *Server) setDebtMark(w http.ResponseWriter, r *http.Request) {
	date, err := domain.ParseDate(r.PostFormValue("date"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	techID, err := strconv.ParseInt(r.PostFormValue("technician_id"), 10, 64)
	if err != nil || techID <= 0 {
		s.fail(w, r, domain.Invalid("не указан кабинет"))
		return
	}
	orderID := int64(0) // 0 — все долги кабинета
	if v := r.PostFormValue("order_id"); v != "" {
		if orderID, err = strconv.ParseInt(v, 10, 64); err != nil || orderID <= 0 {
			s.fail(w, r, domain.Invalid("неверный долг"))
			return
		}
	}
	var method domain.PaymentMethod
	switch v := r.PostFormValue("paid"); v {
	case "cash", "kaspi":
		method = domain.PaymentMethod(v)
	case "no":
		method = ""
	default:
		s.fail(w, r, domain.Invalid("неизвестная отметка"))
		return
	}
	if !s.canMarkCabinet(w, r, techID) {
		return
	}
	if err := s.repo.SetDebtMarks(r.Context(), date, techID, orderID, method); err != nil {
		s.fail(w, r, err)
		return
	}
	back := safeReturn(r.PostFormValue("return"), s.routesURL(r, date))
	http.Redirect(w, r, fmt.Sprintf("%s#stop-%d", back, techID), http.StatusSeeOther)
}

// reopenRoute отменяет завершение маршрута. Курьер — только свой и только в тот же день.
func (s *Server) reopenRoute(w http.ResponseWriter, r *http.Request) {
	date, err := domain.ParseDate(r.PostFormValue("date"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	courierID, err := strconv.ParseInt(r.PostFormValue("courier_id"), 10, 64)
	if err != nil || courierID <= 0 {
		s.fail(w, r, domain.Invalid("не указан курьер"))
		return
	}
	if me := currentUser(r); me.IsCourier() {
		if me.CourierID == 0 || me.CourierID != courierID {
			s.forbidden(w, r)
			return
		}
		if !date.Equal(s.today()) {
			s.fail(w, r, domain.Invalid("отменить завершение можно только в день маршрута — попросите владельца"))
			return
		}
	}
	if err := s.repo.ReopenRoute(r.Context(), courierID, date); err != nil {
		s.fail(w, r, err)
		return
	}
	back := safeReturn(r.PostFormValue("return"), s.routesURL(r, date))
	http.Redirect(w, r, fmt.Sprintf("%s#courier-%d", back, courierID), http.StatusSeeOther)
}

// routesURL — страница маршрутов на день: у курьера своя, у владельца общая.
func (s *Server) routesURL(r *http.Request, date time.Time) string {
	if currentUser(r).IsCourier() {
		return "/my?date=" + date.Format(domain.DateLayout)
	}
	return "/routes?date=" + date.Format(domain.DateLayout)
}

func (s *Server) closeRoute(w http.ResponseWriter, r *http.Request) {
	date, err := domain.ParseDate(r.PostFormValue("date"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if date.After(s.today()) {
		s.fail(w, r, domain.Invalid("маршрут на будущий день закрыть нельзя"))
		return
	}
	courierID, err := strconv.ParseInt(r.PostFormValue("courier_id"), 10, 64)
	if err != nil || courierID <= 0 {
		s.fail(w, r, domain.Invalid("не указан курьер"))
		return
	}
	if me := currentUser(r); me.IsCourier() && (me.CourierID == 0 || me.CourierID != courierID) {
		s.forbidden(w, r)
		return
	}
	if _, err := s.repo.CloseRoute(r.Context(), courierID, date); err != nil {
		s.fail(w, r, err)
		return
	}
	back := safeReturn(r.PostFormValue("return"), s.routesURL(r, date))
	http.Redirect(w, r, fmt.Sprintf("%s#courier-%d", back, courierID), http.StatusSeeOther)
}

func (s *Server) moveDeliveries(w http.ResponseWriter, r *http.Request) {
	from, err := domain.ParseDate(r.PostFormValue("from"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	to, err := domain.ParseDate(r.PostFormValue("to"))
	if err != nil {
		s.fail(w, r, domain.Invalid("выберите день, на который перенести развоз"))
		return
	}
	n, err := s.repo.MoveDeliveries(r.Context(), from, to)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	msg := fmt.Sprintf("Перенесено работ: %d (с %s)", n, from.Format("02.01.2006"))
	http.Redirect(w, r, "/routes?date="+to.Format(domain.DateLayout)+"&moved="+url.QueryEscape(msg), http.StatusSeeOther)
}

// ---------- Курьеры ----------

type couriersPage struct {
	base
	Couriers    []domain.CourierSummary
	Technicians []domain.TechnicianBalance // для распределения: сначала без курьера
	Unassigned  int
	Assigned    string // сообщение после сохранения
}

func (s *Server) couriers(w http.ResponseWriter, r *http.Request) {
	list, err := s.repo.ListCouriers(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	techs, err := s.repo.ListTechnicians(r.Context(), s.today())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page := couriersPage{base: base{"Курьеры", "couriers"}, Couriers: list, Assigned: r.URL.Query().Get("assigned")}
	// Сначала кабинеты без курьера, остальные по алфавиту (как пришли из базы).
	for _, t := range techs {
		if t.CourierID == 0 {
			page.Technicians = append(page.Technicians, t)
			page.Unassigned++
		}
	}
	for _, t := range techs {
		if t.CourierID != 0 {
			page.Technicians = append(page.Technicians, t)
		}
	}
	s.render(w, r, http.StatusOK, "couriers.html", page)
}

// assignCouriers сохраняет распределение кабинетов: поля courier_<id кабинета> = id курьера.
func (s *Server) assignCouriers(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, domain.Invalid("неверные данные формы"))
		return
	}
	assign := map[int64]int64{}
	for key, values := range r.PostForm {
		raw, ok := strings.CutPrefix(key, "courier_")
		if !ok || len(values) == 0 {
			continue
		}
		techID, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			continue
		}
		courierID := int64(0)
		if values[0] != "" {
			if courierID, err = strconv.ParseInt(values[0], 10, 64); err != nil {
				s.fail(w, r, domain.Invalid("неверный курьер"))
				return
			}
		}
		assign[techID] = courierID
	}
	n, err := s.repo.AssignCouriers(r.Context(), assign)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	msg := fmt.Sprintf("Сохранено. Изменено кабинетов: %d", n)
	http.Redirect(w, r, "/couriers?assigned="+url.QueryEscape(msg)+"#assign", http.StatusSeeOther)
}

func (s *Server) createCourier(w http.ResponseWriter, r *http.Request) {
	if _, err := s.repo.CreateCourier(r.Context(), domain.Courier{Name: r.PostFormValue("name"), Active: true}); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/couriers", http.StatusSeeOther)
}

func (s *Server) updateCourier(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	err = s.repo.UpdateCourier(r.Context(), domain.Courier{
		ID:     id,
		Name:   r.PostFormValue("name"),
		Active: r.PostFormValue("active") != "",
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/couriers", http.StatusSeeOther)
}

// ---------- Кабинет курьера ----------

type myPage struct {
	base
	Date       time.Time
	Prev, Next time.Time
	IsToday    bool
	IsWeekend  bool
	HasCourier bool
	Route      domain.Route
	CanClose   bool
	Return     string
}

// myRoute — маршрут вошедшего курьера на день.
func (s *Server) myRoute(w http.ResponseWriter, r *http.Request) {
	me := currentUser(r)
	date, err := s.routeDate(r, "date")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page := myPage{
		base:       base{"Мой маршрут", "my"},
		Date:       date,
		Prev:       domain.PrevWorkday(date),
		Next:       domain.NextWorkday(date),
		IsToday:    date.Equal(s.today()),
		IsWeekend:  domain.IsWeekend(date),
		HasCourier: me.CourierID != 0,
		CanClose:   !date.After(s.today()),
		Return:     "/my?date=" + date.Format(domain.DateLayout),
	}
	if page.HasCourier {
		if page.Route, err = s.repo.Route(r.Context(), me.CourierID, date); err != nil {
			s.fail(w, r, err)
			return
		}
		page.Route.ClosedAt = page.Route.ClosedAt.In(s.loc)
	}
	s.render(w, r, http.StatusOK, "my.html", page)
}
