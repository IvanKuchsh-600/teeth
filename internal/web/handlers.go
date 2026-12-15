package web

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"projectzybi/internal/domain"
)

// ---------- Сводка за день ----------

type dashboardPage struct {
	base
	Date       time.Time
	Prev, Next time.Time
	IsToday    bool
	Saved      bool
	Day        domain.Summary
	Month      domain.Summary
	Orders     ordersView
	Payments   paymentsView
	// Должники: срок оплаты прошёл.
	Debtors      []domain.TechnicianBalance
	TotalOverdue domain.Money
	// Ещё не оплачено, но срок не наступил (сегодняшние работы или текущий месяц).
	TotalPending domain.Money
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	day := s.today()
	if v := r.URL.Query().Get("date"); v != "" {
		d, err := domain.ParseDate(v)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		day = d
	}
	dayFilter := domain.Filter{From: day, To: day}
	mFrom, mTo := domain.MonthRange(day)

	daySum, err := s.repo.Summary(ctx, dayFilter)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	monthSum, err := s.repo.Summary(ctx, domain.Filter{From: mFrom, To: mTo})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	orders, err := s.repo.ListOrders(ctx, dayFilter)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	payments, err := s.repo.ListPayments(ctx, dayFilter)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Долги считаются на выбранную дату: так можно посмотреть и прошлые дни.
	techs, err := s.repo.ListTechnicians(ctx, day)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	page := dashboardPage{
		base:      base{"Сводка", "dashboard"},
		Date:      day,
		Prev:      day.AddDate(0, 0, -1),
		Next:      day.AddDate(0, 0, 1),
		IsToday:   day.Equal(s.today()),
		Saved:     r.URL.Query().Get("saved") == "1",
		Day:       daySum,
		Month:     monthSum,
		Orders:    ordersView{Orders: orders, Return: "/?date=" + day.Format(domain.DateLayout), ShowTech: true},
		Payments:  paymentsView{Payments: payments, Return: "/?date=" + day.Format(domain.DateLayout), ShowTech: true},
	}
	for _, t := range techs {
		if t.Overdue() > 0 {
			page.Debtors = append(page.Debtors, t)
			page.TotalOverdue += t.Overdue()
		}
		page.TotalPending += t.Pending()
	}
	sort.Slice(page.Debtors, func(i, j int) bool { return page.Debtors[i].Overdue() > page.Debtors[j].Overdue() })

	s.render(w, r, http.StatusOK, "dashboard.html", page)
}

// ---------- Приём работы ----------

type orderForm struct {
	TechnicianID         int64
	NewTechnician        string
	NewTechnicianBilling domain.Billing
	NewTechnicianCourier int64
	Date                 string
	Qty                  map[int64]string
	PaidNow              bool
	Method               domain.PaymentMethod
	Note                 string
}

type orderPage struct {
	base
	Error       string
	Form        orderForm
	Technicians []domain.TechnicianBalance
	Services    []domain.Service
	Billings    []domain.Billing
	Methods     []domain.PaymentMethod
	Couriers    []domain.CourierSummary
}

func (s *Server) newOrder(w http.ResponseWriter, r *http.Request) {
	form := orderForm{
		Date:                 s.today().Format(domain.DateLayout),
		Qty:                  map[int64]string{},
		NewTechnicianBilling: domain.BillingImmediate,
		Method:               domain.MethodCash,
	}
	if v := r.URL.Query().Get("date"); v != "" {
		if d, err := domain.ParseDate(v); err == nil {
			form.Date = d.Format(domain.DateLayout)
		}
	}
	form.TechnicianID, _ = strconv.ParseInt(r.URL.Query().Get("technician_id"), 10, 64)
	s.renderOrderForm(w, r, http.StatusOK, form, "")
}

func (s *Server) renderOrderForm(w http.ResponseWriter, r *http.Request, status int, form orderForm, errMsg string) {
	if !form.Method.Valid() {
		form.Method = domain.MethodCash
	}
	if !form.NewTechnicianBilling.Valid() {
		form.NewTechnicianBilling = domain.BillingImmediate
	}
	techs, err := s.repo.ListTechnicians(r.Context(), s.today())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	services, err := s.repo.ListServices(r.Context(), true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	couriers, err := s.repo.ListCouriers(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, status, "order_new.html", orderPage{
		Couriers:    couriers,
		base:        base{"Приём работы", "order"},
		Error:       errMsg,
		Form:        form,
		Technicians: techs,
		Services:    services,
		Billings:    domain.Billings,
		Methods:     domain.PaymentMethods,
	})
}

func (s *Server) createOrder(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, domain.Invalid("неверные данные формы"))
		return
	}
	services, err := s.repo.ListServices(ctx, true)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	form := orderForm{
		NewTechnician:        strings.TrimSpace(r.PostFormValue("new_technician")),
		NewTechnicianBilling: domain.Billing(r.PostFormValue("new_technician_billing")),
		Date:                 r.PostFormValue("date"),
		Note:                 strings.TrimSpace(r.PostFormValue("note")),
		PaidNow:              r.PostFormValue("paid_now") != "",
		Method:               domain.PaymentMethod(r.PostFormValue("method")),
		Qty:                  map[int64]string{},
	}
	form.TechnicianID, _ = strconv.ParseInt(r.PostFormValue("technician_id"), 10, 64)
	form.NewTechnicianCourier, _ = strconv.ParseInt(r.PostFormValue("new_technician_courier"), 10, 64)

	n := domain.NewOrder{TechnicianID: form.TechnicianID, Note: form.Note, PaidNow: form.PaidNow, Method: form.Method}
	var formErr error
	if d, err := domain.ParseDate(form.Date); err != nil {
		formErr = domain.Invalid("укажите дату приёма")
	} else {
		n.ReceivedOn = d
	}
	for _, sv := range services {
		raw := strings.TrimSpace(r.PostFormValue(fmt.Sprintf("qty_%d", sv.ID)))
		form.Qty[sv.ID] = raw
		if raw == "" {
			continue
		}
		q, err := strconv.Atoi(raw)
		if err != nil {
			if formErr == nil {
				formErr = domain.Invalid("количество «%s» должно быть целым числом", sv.Name)
			}
			continue
		}
		n.Items = append(n.Items, domain.NewOrderItem{ServiceID: sv.ID, Quantity: q})
	}
	if formErr == nil {
		formErr = n.ValidateItems()
	}
	if formErr == nil && n.TechnicianID == 0 {
		if form.NewTechnician == "" {
			formErr = domain.Invalid("выберите кабинет из списка или впишите название нового")
		} else {
			id, err := s.repo.CreateTechnician(ctx, domain.Technician{
				Name:      form.NewTechnician,
				Billing:   form.NewTechnicianBilling,
				CourierID: form.NewTechnicianCourier,
			})
			if err != nil {
				formErr = err
			} else {
				n.TechnicianID, form.TechnicianID, form.NewTechnician = id, id, ""
			}
		}
	}
	if formErr == nil {
		_, formErr = s.repo.CreateOrder(ctx, n)
	}
	if formErr != nil {
		var ve *domain.ValidationError
		if !errors.As(formErr, &ve) {
			s.fail(w, r, formErr)
			return
		}
		s.renderOrderForm(w, r, http.StatusUnprocessableEntity, form, ve.Msg)
		return
	}
	http.Redirect(w, r, "/?saved=1&date="+n.ReceivedOn.Format(domain.DateLayout), http.StatusSeeOther)
}

// setOrdersPayment отмечает одну или несколько работ оплаченными (наличные/Kaspi)
// или неоплаченными. Работы передаются полями ids.
func (s *Server) setOrdersPayment(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, domain.Invalid("неверные данные формы"))
		return
	}
	var ids []int64
	for _, v := range r.PostForm["ids"] {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil && id > 0 {
			ids = append(ids, id)
		}
	}
	// Оплата всегда записывается сегодняшним днём.
	paidOn := s.today()

	var err error
	switch action := r.PostFormValue("action"); action {
	case "unpaid":
		err = s.repo.SetOrdersUnpaid(r.Context(), ids)
	case string(domain.MethodCash), string(domain.MethodKaspi):
		err = s.repo.SetOrdersPaid(r.Context(), ids, domain.PaymentMethod(action), paidOn)
	default:
		err = domain.Invalid("неизвестное действие")
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, safeReturn(r.PostFormValue("return"), "/"), http.StatusSeeOther)
}

func (s *Server) deleteOrder(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.repo.DeleteOrder(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, safeReturn(r.PostFormValue("return"), "/"), http.StatusSeeOther)
}

// ---------- Техники ----------

type techniciansPage struct {
	base
	Technicians  []domain.TechnicianBalance
	TotalOverdue domain.Money
	TotalPending domain.Money
	Billings     []domain.Billing
	Couriers     []domain.CourierSummary
}

func (s *Server) technicians(w http.ResponseWriter, r *http.Request) {
	techs, err := s.repo.ListTechnicians(r.Context(), s.today())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	couriers, err := s.repo.ListCouriers(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page := techniciansPage{base: base{"Кабинеты", "technicians"}, Technicians: techs, Billings: domain.Billings, Couriers: couriers}
	for _, t := range techs {
		page.TotalOverdue += t.Overdue()
		page.TotalPending += t.Pending()
	}
	s.render(w, r, http.StatusOK, "technicians.html", page)
}

// technicianFromForm читает поля кабинета из формы.
func technicianFromForm(r *http.Request) domain.Technician {
	courierID, _ := strconv.ParseInt(r.PostFormValue("courier_id"), 10, 64)
	return domain.Technician{
		Name:      r.PostFormValue("name"),
		Phone:     r.PostFormValue("phone"),
		Note:      r.PostFormValue("note"),
		MapURL:    r.PostFormValue("map_url"),
		Billing:   domain.Billing(r.PostFormValue("billing")),
		CourierID: courierID,
	}
}

func (s *Server) createTechnician(w http.ResponseWriter, r *http.Request) {
	id, err := s.repo.CreateTechnician(r.Context(), technicianFromForm(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/technicians/%d", id), http.StatusSeeOther)
}

type technicianPage struct {
	base
	Tech       domain.TechnicianBalance
	Month      time.Time
	PrevMonth  time.Time
	NextMonth  time.Time
	UnpaidView bool // показываем все неоплаченные работы вместо месяца
	Summary    domain.Summary
	Orders     ordersView
	Payments   paymentsView
	Billings   []domain.Billing
	Couriers   []domain.CourierSummary
}

func (s *Server) technician(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	tech, err := s.repo.GetTechnician(ctx, id, s.today())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	month := s.today()
	if v := r.URL.Query().Get("month"); v != "" {
		m, err := time.Parse("2006-01", v)
		if err != nil {
			s.fail(w, r, domain.Invalid("неверный месяц: %q", v))
			return
		}
		month = m
	}
	from, to := domain.MonthRange(month)
	f := domain.Filter{From: from, To: to, TechnicianID: id}
	unpaidView := r.URL.Query().Get("unpaid") == "1"

	sum, err := s.repo.Summary(ctx, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Работы: за месяц или все неоплаченные за всё время.
	orderFilter := f
	ret := fmt.Sprintf("/technicians/%d?month=%s", id, from.Format("2006-01"))
	if unpaidView {
		orderFilter = domain.AllTime()
		orderFilter.TechnicianID = id
		orderFilter.UnpaidOnly = true
		ret = fmt.Sprintf("/technicians/%d?unpaid=1", id)
	}
	orders, err := s.repo.ListOrders(ctx, orderFilter)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	payments, err := s.repo.ListPayments(ctx, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	couriers, err := s.repo.ListCouriers(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "technician.html", technicianPage{
		Couriers:   couriers,
		base:       base{tech.Name, "technicians"},
		Tech:       tech,
		Month:      from,
		PrevMonth:  from.AddDate(0, -1, 0),
		NextMonth:  from.AddDate(0, 1, 0),
		UnpaidView: unpaidView,
		Summary:    sum,
		Orders:     ordersView{Orders: orders, Return: ret},
		Payments:   paymentsView{Payments: payments, Return: ret},
		Billings:   domain.Billings,
	})
}

func (s *Server) updateTechnician(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	t := technicianFromForm(r)
	t.ID = id
	if err := s.repo.UpdateTechnician(r.Context(), t); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/technicians/%d", id), http.StatusSeeOther)
}

// ---------- Оплаты ----------

// deletePayment удаляет оплату без привязки к работе (аванс).
// Оплаты работ снимаются через статус «Не оплачено».
func (s *Server) deletePayment(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.repo.DeletePayment(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, safeReturn(r.PostFormValue("return"), "/"), http.StatusSeeOther)
}

// ---------- Цены ----------

type settingsPage struct {
	base
	Services []domain.Service
	Saved    bool
}

func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	services, err := s.repo.ListServices(r.Context(), false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "settings.html", settingsPage{
		base:     base{"Цены", "settings"},
		Services: services,
		Saved:    r.URL.Query().Get("saved") == "1",
	})
}

func (s *Server) updateService(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	price, err := parseMoney(r.PostFormValue("price"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.repo.UpdateService(r.Context(), id, price, r.PostFormValue("active") != ""); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/settings?saved=1", http.StatusSeeOther)
}
