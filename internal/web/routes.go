package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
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
	s.render(w, http.StatusOK, "routes.html", page)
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

	var mark *domain.StopMark
	switch kind := r.PostFormValue("kind"); kind {
	case "cash":
		mark = nil // по умолчанию: отдаёт всё наличными
	case string(domain.MarkKaspi), string(domain.MarkNotPaid):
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
	http.Redirect(w, r, fmt.Sprintf("/routes?date=%s#stop-%d", date.Format(domain.DateLayout), techID), http.StatusSeeOther)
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
	if _, err := s.repo.CloseRoute(r.Context(), courierID, date); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/routes?date=%s#courier-%d", date.Format(domain.DateLayout), courierID), http.StatusSeeOther)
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
	Couriers []domain.CourierSummary
}

func (s *Server) couriers(w http.ResponseWriter, r *http.Request) {
	list, err := s.repo.ListCouriers(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, http.StatusOK, "couriers.html", couriersPage{base{"Курьеры", "couriers"}, list})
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
