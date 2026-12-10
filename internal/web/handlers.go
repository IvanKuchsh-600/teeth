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
	Debtors    []domain.TechnicianBalance
	TotalDebt  domain.Money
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
	techs, err := s.repo.ListTechnicians(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	var debtors []domain.TechnicianBalance
	var totalDebt domain.Money
	for _, t := range techs {
		if t.Debt() > 0 {
			debtors = append(debtors, t)
			totalDebt += t.Debt()
		}
	}
	sort.Slice(debtors, func(i, j int) bool { return debtors[i].Debt() > debtors[j].Debt() })

	ret := "/?date=" + day.Format(domain.DateLayout)
	s.render(w, http.StatusOK, "dashboard.html", dashboardPage{
		base:      base{"Сводка", "dashboard"},
		Date:      day,
		Prev:      day.AddDate(0, 0, -1),
		Next:      day.AddDate(0, 0, 1),
		IsToday:   day.Equal(s.today()),
		Saved:     r.URL.Query().Get("saved") == "1",
		Day:       daySum,
		Month:     monthSum,
		Orders:    ordersView{Orders: orders, Return: ret, ShowTech: true, Statuses: domain.OrderStatuses},
		Payments:  paymentsView{Payments: payments, Return: ret, ShowTech: true},
		Debtors:   debtors,
		TotalDebt: totalDebt,
	})
}

// ---------- Приём работы ----------

type orderForm struct {
	TechnicianID  int64
	NewTechnician string
	Date          string
	Qty           map[int64]string
	PaidNow       bool
	Note          string
}

type orderPage struct {
	base
	Error       string
	Form        orderForm
	Technicians []domain.TechnicianBalance
	Services    []domain.Service
}

func (s *Server) newOrder(w http.ResponseWriter, r *http.Request) {
	form := orderForm{Date: s.today().Format(domain.DateLayout), Qty: map[int64]string{}}
	if v := r.URL.Query().Get("date"); v != "" {
		if d, err := domain.ParseDate(v); err == nil {
			form.Date = d.Format(domain.DateLayout)
		}
	}
	form.TechnicianID, _ = strconv.ParseInt(r.URL.Query().Get("technician_id"), 10, 64)
	s.renderOrderForm(w, r, http.StatusOK, form, "")
}

func (s *Server) renderOrderForm(w http.ResponseWriter, r *http.Request, status int, form orderForm, errMsg string) {
	techs, err := s.repo.ListTechnicians(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	services, err := s.repo.ListServices(r.Context(), true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, status, "order_new.html", orderPage{
		base:        base{"Приём работы", "order"},
		Error:       errMsg,
		Form:        form,
		Technicians: techs,
		Services:    services,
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
		NewTechnician: strings.TrimSpace(r.PostFormValue("new_technician")),
		Date:          r.PostFormValue("date"),
		Note:          strings.TrimSpace(r.PostFormValue("note")),
		PaidNow:       r.PostFormValue("paid_now") != "",
		Qty:           map[int64]string{},
	}
	form.TechnicianID, _ = strconv.ParseInt(r.PostFormValue("technician_id"), 10, 64)

	n := domain.NewOrder{TechnicianID: form.TechnicianID, Note: form.Note, PaidNow: form.PaidNow}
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
			formErr = domain.Invalid("выберите техника из списка или впишите имя нового")
		} else {
			id, err := s.repo.CreateTechnician(ctx, domain.Technician{Name: form.NewTechnician})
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

func (s *Server) orderStatus(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.repo.UpdateOrderStatus(r.Context(), id, domain.OrderStatus(r.PostFormValue("status"))); err != nil {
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
	Technicians []domain.TechnicianBalance
	TotalDebt   domain.Money
}

func (s *Server) technicians(w http.ResponseWriter, r *http.Request) {
	techs, err := s.repo.ListTechnicians(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var total domain.Money
	for _, t := range techs {
		if t.Debt() > 0 {
			total += t.Debt()
		}
	}
	s.render(w, http.StatusOK, "technicians.html", techniciansPage{base{"Техники", "technicians"}, techs, total})
}

func (s *Server) createTechnician(w http.ResponseWriter, r *http.Request) {
	id, err := s.repo.CreateTechnician(r.Context(), domain.Technician{
		Name:  r.PostFormValue("name"),
		Phone: r.PostFormValue("phone"),
		Note:  r.PostFormValue("note"),
	})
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
	Summary    domain.Summary
	Orders     ordersView
	Payments   paymentsView
	Today      time.Time
	SuggestPay domain.Money
}

func (s *Server) technician(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	tech, err := s.repo.GetTechnician(ctx, id)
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

	sum, err := s.repo.Summary(ctx, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	orders, err := s.repo.ListOrders(ctx, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	payments, err := s.repo.ListPayments(ctx, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	suggest := tech.Debt()
	if suggest < 0 {
		suggest = 0
	}
	ret := fmt.Sprintf("/technicians/%d?month=%s", id, from.Format("2006-01"))
	s.render(w, http.StatusOK, "technician.html", technicianPage{
		base:       base{tech.Name, "technicians"},
		Tech:       tech,
		Month:      from,
		PrevMonth:  from.AddDate(0, -1, 0),
		NextMonth:  from.AddDate(0, 1, 0),
		Summary:    sum,
		Orders:     ordersView{Orders: orders, Return: ret, Statuses: domain.OrderStatuses},
		Payments:   paymentsView{Payments: payments, Return: ret},
		Today:      s.today(),
		SuggestPay: suggest,
	})
}

func (s *Server) updateTechnician(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	err = s.repo.UpdateTechnician(r.Context(), domain.Technician{
		ID:    id,
		Name:  r.PostFormValue("name"),
		Phone: r.PostFormValue("phone"),
		Note:  r.PostFormValue("note"),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/technicians/%d", id), http.StatusSeeOther)
}

// ---------- Оплаты ----------

func (s *Server) createPayment(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	amount, err := parseMoney(r.PostFormValue("amount"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	paidOn, err := domain.ParseDate(r.PostFormValue("date"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.repo.CreatePayment(r.Context(), domain.NewPayment{
		TechnicianID: id,
		Amount:       amount,
		PaidOn:       paidOn,
		Note:         r.PostFormValue("note"),
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, safeReturn(r.PostFormValue("return"), fmt.Sprintf("/technicians/%d", id)), http.StatusSeeOther)
}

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
	s.render(w, http.StatusOK, "settings.html", settingsPage{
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
