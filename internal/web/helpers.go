package web

import (
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"

	"projectzybi/internal/domain"
)

var monthsNominative = [...]string{"Январь", "Февраль", "Март", "Апрель", "Май", "Июнь",
	"Июль", "Август", "Сентябрь", "Октябрь", "Ноябрь", "Декабрь"}

var weekdays = [...]string{"Воскресенье", "Понедельник", "Вторник", "Среда", "Четверг", "Пятница", "Суббота"}

var weekdaysShort = [...]string{"вс", "пн", "вт", "ср", "чт", "пт", "сб"}

func monthLabel(t time.Time) string {
	return fmt.Sprintf("%s %d", monthsNominative[t.Month()-1], t.Year())
}

var templateFuncs = template.FuncMap{
	"money":   func(m domain.Money) string { return m.String() },
	"date":    func(t time.Time) string { return t.Format("02.01.2006") },
	"short":   func(t time.Time) string { return weekdaysShort[t.Weekday()] + " " + t.Format("02.01") },
	"clock":   func(t time.Time) string { return t.Format("15:04") },
	"iso":     func(t time.Time) string { return t.Format(domain.DateLayout) },
	"month":   func(t time.Time) string { return t.Format("2006-01") },
	"weekday": func(t time.Time) string { return weekdays[t.Weekday()] },
	"monthLabel": monthLabel,
	"positive": func(m domain.Money) bool { return m > 0 },
	"negative": func(m domain.Money) bool { return m < 0 },
	"neg":      func(m domain.Money) domain.Money { return -m },
	"sub":      func(a, b domain.Money) domain.Money { return a - b },
	"lower":    strings.ToLower,
	// me — текущий пользователь; подменяется в render для каждого запроса.
	"me": func() *domain.User { return nil },
	// routeCard — данные для общей карточки маршрута.
	"routeCard": func(r domain.Route, canClose, isToday bool, ret string) routeView {
		return routeView{Route: r, CanClose: canClose, IsToday: isToday, Return: ret}
	},
}

// routeView — карточка маршрута курьера (на «Развозе» и в кабинете курьера).
type routeView struct {
	Route    domain.Route
	CanClose bool   // день наступил — маршрут можно завершить
	IsToday  bool   // маршрут на сегодня (курьер может отменить завершение только в этот день)
	Return   string // куда вернуться после отметки
}

// pathID читает числовой {id} из пути.
func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, domain.ErrNotFound
	}
	return id, nil
}

// parseMoney разбирает сумму, введённую пользователем ("11 000", "11000").
func parseMoney(s string) (domain.Money, error) {
	s = strings.Map(func(r rune) rune {
		if r == ' ' || r == ' ' || r == '_' {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSuffix(strings.TrimSuffix(s, "₸"), "тг")
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, domain.Invalid("сумма должна быть целым числом в тенге")
	}
	return domain.Money(n), nil
}

// safeReturn возвращает адрес для редиректа, только если он внутри сайта.
func safeReturn(v, fallback string) string {
	if strings.HasPrefix(v, "/") && !strings.HasPrefix(v, "//") && !strings.HasPrefix(v, "/\\") {
		return v
	}
	return fallback
}

// ordersView — данные для общей таблицы работ.
type ordersView struct {
	Orders   []domain.Order
	Return   string
	ShowTech bool
}

// HasUnpaid — есть ли в списке неоплаченные работы.
func (v ordersView) HasUnpaid() bool { return v.Unpaid() > 0 }

// Unpaid — сколько не оплачено по работам списка.
func (v ordersView) Unpaid() domain.Money {
	var sum domain.Money
	for _, o := range v.Orders {
		if d := o.Total() - o.PaidAmount; d > 0 {
			sum += d
		}
	}
	return sum
}

func (v ordersView) Total() domain.Money {
	var sum domain.Money
	for _, o := range v.Orders {
		sum += o.Total()
	}
	return sum
}

// paymentsView — данные для общей таблицы оплат.
type paymentsView struct {
	Payments []domain.Payment
	Return   string
	ShowTech bool
}

func (v paymentsView) Total() domain.Money {
	var sum domain.Money
	for _, p := range v.Payments {
		sum += p.Amount
	}
	return sum
}
