// Package domain содержит бизнес-сущности CRM и правила их проверки.
// Пакет не зависит ни от базы данных, ни от HTTP.
package domain

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ErrNotFound — запись не найдена.
var ErrNotFound = errors.New("не найдено")

// ValidationError — ошибка во входных данных, текст показывается пользователю.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// Invalid создаёт ValidationError.
func Invalid(format string, args ...any) error {
	return &ValidationError{Msg: fmt.Sprintf(format, args...)}
}

// Money — сумма в тенге (целое число, без тиынов).
type Money int64

// Int возвращает сумму как число (для HTML-атрибутов и JS).
func (m Money) Int() int64 { return int64(m) }

// String форматирует сумму: 11000 -> "11 000 ₸".
func (m Money) String() string {
	n := int64(m)
	sign := ""
	if n < 0 {
		sign = "−"
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	pre := len(s) % 3
	for i, c := range s {
		if i > 0 && (i-pre)%3 == 0 {
			b.WriteRune(' ')
		}
		b.WriteRune(c)
	}
	return sign + b.String() + " ₸"
}

// ---------- Даты ----------

// DateLayout — формат даты в URL и формах.
const DateLayout = "2006-01-02"

// DateOf отбрасывает время и возвращает календарную дату (в UTC, полночь).
func DateOf(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// ParseDate разбирает дату вида 2026-12-10.
func ParseDate(s string) (time.Time, error) {
	t, err := time.Parse(DateLayout, strings.TrimSpace(s))
	if err != nil {
		return time.Time{}, Invalid("неверная дата: %q", s)
	}
	return t, nil
}

// MonthRange возвращает первый и последний день месяца, в который входит дата.
func MonthRange(t time.Time) (from, to time.Time) {
	from = time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
	to = from.AddDate(0, 1, -1)
	return from, to
}

// Filter — общий фильтр по периоду и (необязательно) технику.
type Filter struct {
	From, To     time.Time
	TechnicianID int64 // 0 — все техники
	UnpaidOnly   bool  // только неоплаченные работы (для списка работ)
}

// AllTime — фильтр «за всё время».
func AllTime() Filter {
	return Filter{
		From: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC),
		To:   time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

// ---------- Тип расчёта ----------

// Billing — как техник рассчитывается за работу.
type Billing string

const (
	BillingImmediate Billing = "immediate" // сразу при сдаче работы
	BillingMonthly   Billing = "monthly"   // в конце месяца
)

// Billings — все типы расчёта.
var Billings = []Billing{BillingImmediate, BillingMonthly}

// Label — название для интерфейса.
func (b Billing) Label() string {
	switch b {
	case BillingImmediate:
		return "Сразу"
	case BillingMonthly:
		return "В конце месяца"
	}
	return string(b)
}

// Valid проверяет, что тип расчёта известен.
func (b Billing) Valid() bool { return b == BillingImmediate || b == BillingMonthly }

// DueCutoff — работы, принятые РАНЬШЕ этой даты, уже должны быть оплачены
// на дату asOf. Для «сразу» — всё до сегодняшнего дня, для «в конце месяца» —
// всё до начала текущего месяца.
func (b Billing) DueCutoff(asOf time.Time) time.Time {
	if b == BillingMonthly {
		from, _ := MonthRange(asOf)
		return from
	}
	return DateOf(asOf)
}

// ---------- Способ оплаты ----------

// PaymentMethod — способ оплаты.
type PaymentMethod string

const (
	MethodCash  PaymentMethod = "cash"  // наличные
	MethodKaspi PaymentMethod = "kaspi" // онлайн, Kaspi
)

// PaymentMethods — все способы оплаты.
var PaymentMethods = []PaymentMethod{MethodCash, MethodKaspi}

// Label — название для интерфейса.
func (m PaymentMethod) Label() string {
	switch m {
	case MethodCash:
		return "Наличные"
	case MethodKaspi:
		return "Kaspi"
	}
	return string(m)
}

// Valid проверяет, что способ оплаты известен.
func (m PaymentMethod) Valid() bool { return m == MethodCash || m == MethodKaspi }

// ---------- Техники ----------

// Technician — зубной техник, который сдаёт работу.
type Technician struct {
	ID        int64
	Name      string
	Phone     string
	Note      string
	Billing   Billing
	CreatedAt time.Time
}

// Normalize обрезает пробелы в полях и ставит тип расчёта по умолчанию.
func (t *Technician) Normalize() {
	t.Name = strings.Join(strings.Fields(t.Name), " ")
	t.Phone = strings.TrimSpace(t.Phone)
	t.Note = strings.TrimSpace(t.Note)
	if t.Billing == "" {
		t.Billing = BillingImmediate
	}
}

// Validate проверяет поля техника.
func (t Technician) Validate() error {
	switch {
	case !t.Billing.Valid():
		return Invalid("выберите, как техник рассчитывается")
	case t.Name == "":
		return Invalid("укажите имя техника")
	case utf8.RuneCountInString(t.Name) > 100:
		return Invalid("имя техника слишком длинное (максимум 100 символов)")
	case utf8.RuneCountInString(t.Phone) > 50:
		return Invalid("телефон слишком длинный")
	case utf8.RuneCountInString(t.Note) > 500:
		return Invalid("заметка слишком длинная (максимум 500 символов)")
	}
	return nil
}

// TechnicianBalance — расчёты техника на определённую дату.
type TechnicianBalance struct {
	Technician
	Accrued   Money // стоимость всех работ на дату
	Paid      Money // получено денег всего на дату
	Unpaid    Money // стоимость неоплаченных работ
	UnpaidDue Money // из них работы, срок оплаты которых уже прошёл
	Credit    Money // оплаты без привязки к работе (аванс)
}

// Debt — сколько техник не доплатил всего (отрицательное значение — аванс).
func (b TechnicianBalance) Debt() Money { return b.Unpaid - b.Credit }

// Overdue — просроченный долг: неоплаченные работы, срок оплаты которых прошёл
// (за вычетом аванса).
func (b TechnicianBalance) Overdue() Money {
	if d := b.UnpaidDue - b.Credit; d > 0 {
		return d
	}
	return 0
}

// Pending — сумма, срок оплаты которой ещё не наступил
// (сегодняшние работы для «сразу», текущий месяц для «в конце месяца»).
func (b TechnicianBalance) Pending() Money {
	if p := b.Debt() - b.Overdue(); p > 0 {
		return p
	}
	return 0
}

// ---------- Виды работ ----------

// Service — вид работы с ценой за единицу (например, «Цирконий» — 1100 ₸).
type Service struct {
	ID        int64
	Code      string
	Name      string
	UnitPrice Money
	Active    bool
}

// ---------- Работы (приёмы) ----------

// OrderStatus — состояние принятой работы.
type OrderStatus string

const (
	StatusAccepted  OrderStatus = "accepted"  // принята
	StatusReady     OrderStatus = "ready"     // готова
	StatusDelivered OrderStatus = "delivered" // выдана технику
)

// OrderStatuses — все статусы по порядку.
var OrderStatuses = []OrderStatus{StatusAccepted, StatusReady, StatusDelivered}

// Label — название статуса для интерфейса.
func (s OrderStatus) Label() string {
	switch s {
	case StatusAccepted:
		return "Принята"
	case StatusReady:
		return "Готова"
	case StatusDelivered:
		return "Выдана"
	}
	return string(s)
}

// Valid проверяет, что статус известен.
func (s OrderStatus) Valid() bool {
	for _, v := range OrderStatuses {
		if v == s {
			return true
		}
	}
	return false
}

// OrderItem — строка работы: вид, количество, цена на момент приёма.
type OrderItem struct {
	ServiceID   int64
	ServiceName string
	Quantity    int
	UnitPrice   Money
}

// Total — стоимость строки.
func (i OrderItem) Total() Money { return Money(i.Quantity) * i.UnitPrice }

// Order — работа, принятая от техника в определённый день.
type Order struct {
	ID                int64
	TechnicianID      int64
	TechnicianName    string
	TechnicianBilling Billing
	ReceivedOn        time.Time
	Status            OrderStatus
	Note              string
	Items             []OrderItem
	PaidAmount        Money         // сколько оплачено за эту работу
	PaidMethod        PaymentMethod // как оплатили (если оплатили)
	CreatedAt         time.Time
}

// Total — стоимость всей работы.
func (o Order) Total() Money {
	var sum Money
	for _, it := range o.Items {
		sum += it.Total()
	}
	return sum
}

// Units — общее количество единиц.
func (o Order) Units() int {
	n := 0
	for _, it := range o.Items {
		n += it.Quantity
	}
	return n
}

// Paid — работа оплачена полностью.
func (o Order) Paid() bool { return o.PaidAmount > 0 && o.PaidAmount >= o.Total() }

// MaxBulkOrders — сколько работ можно отметить за один раз.
const MaxBulkOrders = 500

// ValidateOrderIDs проверяет список работ для массовой отметки оплаты.
func ValidateOrderIDs(ids []int64) error {
	if len(ids) == 0 {
		return Invalid("отметьте галочками хотя бы одну работу")
	}
	if len(ids) > MaxBulkOrders {
		return Invalid("слишком много работ за один раз (максимум %d)", MaxBulkOrders)
	}
	return nil
}

// NewOrderItem — количество по одному виду работ при приёме.
type NewOrderItem struct {
	ServiceID int64
	Quantity  int
}

// NewOrder — данные для приёма новой работы.
type NewOrder struct {
	TechnicianID int64
	ReceivedOn   time.Time
	Note         string
	Items        []NewOrderItem
	PaidNow      bool          // деньги оставили вместе с работой
	Method       PaymentMethod // способ оплаты, если PaidNow
}

// MaxUnitsPerItem — защита от опечаток (например, 1100 вместо 11).
const MaxUnitsPerItem = 1000

// ValidateItems проверяет дату и количества (без техника).
func (n NewOrder) ValidateItems() error {
	if n.ReceivedOn.IsZero() {
		return Invalid("укажите дату приёма")
	}
	if utf8.RuneCountInString(n.Note) > 500 {
		return Invalid("комментарий слишком длинный (максимум 500 символов)")
	}
	if n.PaidNow && !n.Method.Valid() {
		return Invalid("выберите способ оплаты: наличные или Kaspi")
	}
	seen := map[int64]bool{}
	total := 0
	for _, it := range n.Items {
		if it.Quantity < 0 {
			return Invalid("количество не может быть отрицательным")
		}
		if it.Quantity > MaxUnitsPerItem {
			return Invalid("слишком большое количество: %d (максимум %d за раз)", it.Quantity, MaxUnitsPerItem)
		}
		if seen[it.ServiceID] {
			return Invalid("вид работы указан дважды")
		}
		seen[it.ServiceID] = true
		total += it.Quantity
	}
	if total == 0 {
		return Invalid("укажите количество хотя бы по одному виду работ")
	}
	return nil
}

// Validate проверяет приём работы целиком.
func (n NewOrder) Validate() error {
	if n.TechnicianID <= 0 {
		return Invalid("выберите техника")
	}
	return n.ValidateItems()
}

// ---------- Оплаты ----------

// Payment — деньги, полученные от техника.
type Payment struct {
	ID             int64
	TechnicianID   int64
	TechnicianName string
	OrderID        *int64 // заполнено, если оплата сделана при сдаче конкретной работы
	Amount         Money
	Method         PaymentMethod
	PaidOn         time.Time
	Note           string
	CreatedAt      time.Time
}

// NewPayment — данные новой оплаты.
type NewPayment struct {
	TechnicianID int64
	Amount       Money
	Method       PaymentMethod
	PaidOn       time.Time
	Note         string
}

// Validate проверяет оплату.
func (p NewPayment) Validate() error {
	switch {
	case p.TechnicianID <= 0:
		return Invalid("не указан техник")
	case !p.Method.Valid():
		return Invalid("выберите способ оплаты: наличные или Kaspi")
	case p.Amount <= 0:
		return Invalid("сумма оплаты должна быть больше нуля")
	case p.Amount > 100_000_000:
		return Invalid("слишком большая сумма")
	case p.PaidOn.IsZero():
		return Invalid("укажите дату оплаты")
	case utf8.RuneCountInString(p.Note) > 500:
		return Invalid("комментарий слишком длинный (максимум 500 символов)")
	}
	return nil
}

// ---------- Отчёты ----------

// ServiceTotal — итог по одному виду работ за период.
type ServiceTotal struct {
	ServiceID   int64
	ServiceName string
	Quantity    int
	Amount      Money
}

// Summary — итоги за период: сколько работы принято и сколько денег получено.
type Summary struct {
	From, To   time.Time
	ByService  []ServiceTotal
	Units      int
	Work       Money // стоимость работ, принятых за период
	WorkPaid   Money // из них уже оплачено
	WorkUnpaid Money // из них ещё не оплачено
	Paid       Money // денег получено за период (по дате оплаты)
	PaidCash   Money // из них наличными
	PaidKaspi  Money // из них через Kaspi
}
