// Package domain содержит бизнес-сущности CRM и правила их проверки.
// Пакет не зависит ни от базы данных, ни от HTTP.
package domain

import (
	"errors"
	"fmt"
	"net/url"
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

// IsWeekend — суббота или воскресенье.
func IsWeekend(t time.Time) bool {
	return t.Weekday() == time.Saturday || t.Weekday() == time.Sunday
}

// NextWorkday — следующий рабочий день (пн–пт) после даты.
// Так считается день развоза работы: после пятницы и выходных — понедельник.
func NextWorkday(t time.Time) time.Time {
	d := DateOf(t).AddDate(0, 0, 1)
	for IsWeekend(d) {
		d = d.AddDate(0, 0, 1)
	}
	return d
}

// PrevWorkday — предыдущий рабочий день (пн–пт) перед датой.
func PrevWorkday(t time.Time) time.Time {
	d := DateOf(t).AddDate(0, 0, -1)
	for IsWeekend(d) {
		d = d.AddDate(0, 0, -1)
	}
	return d
}

// RouteDay — ближайший день развоза начиная с даты (в выходные — понедельник).
func RouteDay(t time.Time) time.Time {
	d := DateOf(t)
	for IsWeekend(d) {
		d = d.AddDate(0, 0, 1)
	}
	return d
}

// Filter — общий фильтр по периоду и (необязательно) кабинету.
type Filter struct {
	From, To     time.Time
	TechnicianID int64     // 0 — все кабинеты
	UnpaidOnly   bool      // только неоплаченные работы (для списка работ)
	DeliverOn    time.Time // только работы с этим днём развоза (если задан)
	CourierID    int64     // только кабинеты этого курьера (0 — все)
	NoCourier    bool      // только кабинеты без курьера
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

// DueCutoff — граница срока оплаты на дату asOf.
// Для «сразу» — работы, доставленные (день развоза) РАНЬШЕ этой даты:
// деньги отдают курьеру при доставке, не отдал — со следующего дня должник.
// Для «в конце месяца» — работы, принятые раньше начала текущего месяца.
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

// ---------- Кабинеты ----------

// Technician — кабинет (зуботехническая лаборатория/стоматология), который сдаёт работу.
// В интерфейсе называется «кабинет».
type Technician struct {
	ID          int64
	Name        string
	Phone       string
	Note        string
	Billing     Billing
	MapURL      string // ссылка на адрес в 2ГИС (или другой карте)
	CourierID   int64  // 0 — курьер не назначен
	CourierName string // только для чтения
	CreatedAt   time.Time
}

// ExtractURL достаёт ссылку из вставленного текста: 2ГИС при «Поделиться»
// копирует название и адрес вместе со ссылкой.
func ExtractURL(s string) string {
	s = strings.TrimSpace(s)
	i := strings.Index(s, "https://")
	if i < 0 {
		i = strings.Index(s, "http://")
	}
	if i < 0 {
		return s
	}
	s = s[i:]
	if j := strings.IndexAny(s, " \t\r\n"); j >= 0 {
		s = s[:j]
	}
	return s
}

// Is2GIS — ссылка ведёт на 2ГИС.
func (t Technician) Is2GIS() bool {
	u, err := url.Parse(t.MapURL)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "2gis.kz" || h == "2gis.ru" || h == "2gis.com" || strings.HasSuffix(h, ".2gis.kz") ||
		strings.HasSuffix(h, ".2gis.ru") || strings.HasSuffix(h, ".2gis.com")
}

// Normalize обрезает пробелы в полях и ставит тип расчёта по умолчанию.
func (t *Technician) Normalize() {
	t.Name = strings.Join(strings.Fields(t.Name), " ")
	t.Phone = strings.TrimSpace(t.Phone)
	t.Note = strings.TrimSpace(t.Note)
	t.MapURL = ExtractURL(t.MapURL)
	if t.Billing == "" {
		t.Billing = BillingImmediate
	}
}

// Validate проверяет поля техника.
func (t Technician) Validate() error {
	switch {
	case !t.Billing.Valid():
		return Invalid("выберите, как кабинет рассчитывается")
	case t.CourierID < 0:
		return Invalid("неверный курьер")
	case t.Name == "":
		return Invalid("укажите название кабинета")
	case utf8.RuneCountInString(t.Name) > 100:
		return Invalid("название кабинета слишком длинное (максимум 100 символов)")
	case utf8.RuneCountInString(t.Phone) > 50:
		return Invalid("телефон слишком длинный")
	case utf8.RuneCountInString(t.Note) > 500:
		return Invalid("заметка слишком длинная (максимум 500 символов)")
	case len(t.MapURL) > 1000:
		return Invalid("ссылка на карту слишком длинная")
	}
	if t.MapURL != "" {
		u, err := url.Parse(t.MapURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return Invalid("ссылка на карту должна начинаться с https:// — скопируйте её в 2ГИС кнопкой «Поделиться»")
		}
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
	DeliverOn         time.Time // день развоза курьером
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

// PartiallyPaid — за работу отдали часть денег.
func (o Order) PartiallyPaid() bool { return o.PaidAmount > 0 && o.PaidAmount < o.Total() }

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
		return Invalid("выберите кабинет")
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
		return Invalid("не указан кабинет")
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

// ---------- Курьеры и развоз ----------

// Courier — курьер, который развозит работы по своим кабинетам.
type Courier struct {
	ID     int64
	Name   string
	Active bool
}

// Normalize обрезает пробелы в имени.
func (c *Courier) Normalize() { c.Name = strings.Join(strings.Fields(c.Name), " ") }

// Validate проверяет данные курьера.
func (c Courier) Validate() error {
	switch {
	case c.Name == "":
		return Invalid("укажите имя курьера")
	case utf8.RuneCountInString(c.Name) > 100:
		return Invalid("имя курьера слишком длинное (максимум 100 символов)")
	}
	return nil
}

// CourierSummary — курьер и число его кабинетов.
type CourierSummary struct {
	Courier
	Cabinets int
}

// StopMarkKind — отметка курьера по сегодняшней работе кабинета.
// Без отметки считается, что за сегодняшнюю работу отдали всё наличными.
type StopMarkKind string

const (
	MarkCash    StopMarkKind = "cash"     // отдал всё наличными
	MarkKaspi   StopMarkKind = "kaspi"    // отдал всё через Kaspi
	MarkPartial StopMarkKind = "partial"  // отдал часть
	MarkNotPaid StopMarkKind = "not_paid" // не отдал
)

// StopMark — отметка курьера.
type StopMark struct {
	Kind   StopMarkKind
	Amount Money         // для «отдал часть»
	Method PaymentMethod // для «отдал часть»
}

// Validate проверяет отметку.
func (m StopMark) Validate() error {
	switch m.Kind {
	case MarkCash, MarkKaspi, MarkNotPaid:
		return nil
	case MarkPartial:
		if m.Amount <= 0 {
			return Invalid("впишите сумму, которую отдали")
		}
		if m.Amount > 100_000_000 {
			return Invalid("слишком большая сумма")
		}
		if !m.Method.Valid() {
			return Invalid("выберите способ оплаты: наличные или Kaspi")
		}
		return nil
	}
	return Invalid("неизвестная отметка")
}

// RouteDebt — неоплаченная работа кабинета в маршруте.
type RouteDebt struct {
	Order  Order
	Left   Money         // сколько не доплачено
	PaidBy PaymentMethod // для старого долга: курьер отметил «оплатил» (наличные/Kaspi); "" — не оплачен
}

// RouteStop — кабинет в маршруте курьера на день.
type RouteStop struct {
	Technician
	Deliveries []Order     // работы, которые нужно отвезти в этот день
	Today      []RouteDebt // неоплаченные работы этого дня: по умолчанию их оплачивают курьеру
	Debts      []RouteDebt // старые долги (работы прошлых дней), от старых к новым: по умолчанию не оплачены
	Collected  Money       // сколько получено по этому маршруту (после закрытия)
	// HasDelivery — в этот день кабинету везут работу (иначе только старый долг).
	HasDelivery bool
	Mark        *StopMark // отметка по сегодняшней работе
}

// TodayDue — сколько должны отдать за работу этого дня.
func (s RouteStop) TodayDue() Money {
	var sum Money
	for _, d := range s.Today {
		sum += d.Left
	}
	return sum
}

// OldDebt — сумма старых долгов.
func (s RouteStop) OldDebt() Money {
	var sum Money
	for _, d := range s.Debts {
		sum += d.Left
	}
	return sum
}

// Due — всего долга у кабинета (сегодня + старые долги).
func (s RouteStop) Due() Money { return s.TodayDue() + s.OldDebt() }

// Collect — сколько и как будет получено за сегодняшнюю работу при закрытии маршрута.
func (s RouteStop) Collect() (Money, PaymentMethod) {
	due := s.TodayDue()
	if due <= 0 {
		return 0, ""
	}
	switch s.MarkKind() {
	case string(MarkCash):
		return due, MethodCash
	case string(MarkKaspi):
		return due, MethodKaspi
	case string(MarkPartial):
		return min(s.Mark.Amount, due), s.Mark.Method
	}
	return 0, ""
}

// DebtsPaid — сколько старых долгов курьер отметил оплаченными.
func (s RouteStop) DebtsPaid() Money {
	var sum Money
	for _, d := range s.Debts {
		if d.PaidBy != "" {
			sum += d.Left
		}
	}
	return sum
}

// DebtsMarked — сколько старых долгов отмечено оплаченными (штук).
func (s RouteStop) DebtsMarked() int {
	n := 0
	for _, d := range s.Debts {
		if d.PaidBy != "" {
			n++
		}
	}
	return n
}

// CollectAmount — сколько всего будет получено при закрытии (сегодня + отмеченные долги).
func (s RouteStop) CollectAmount() Money {
	a, _ := s.Collect()
	return a + s.DebtsPaid()
}

// TodayLeft — сколько останется долга за сегодняшнюю работу.
func (s RouteStop) TodayLeft() Money { a, _ := s.Collect(); return s.TodayDue() - a }

// Left — сколько всего останется долга после закрытия маршрута.
func (s RouteStop) Left() Money { return s.Due() - s.CollectAmount() }

// MarkKind — действующая отметка по сегодняшней работе: явная или "cash" по умолчанию.
func (s RouteStop) MarkKind() string {
	if s.Mark != nil {
		return string(s.Mark.Kind)
	}
	return string(MarkCash)
}

// Marked — курьер поставил отметку сам (а не действует отметка по умолчанию).
func (s RouteStop) Marked() bool { return s.Mark != nil }

// Route — маршрут курьера на день.
type Route struct {
	Courier   Courier
	Date      time.Time
	Stops     []RouteStop
	Closed    bool
	ClosedAt  time.Time
	Collected Money
	Reopened  bool // завершение отменяли: сам в 17:00 уже не закроется
}

// TotalDue — сколько всего должны кабинеты маршрута.
func (r Route) TotalDue() Money {
	var sum Money
	for _, s := range r.Stops {
		sum += s.Due()
	}
	return sum
}

// TotalCollect — сколько будет получено при закрытии.
func (r Route) TotalCollect() Money {
	var sum Money
	for _, s := range r.Stops {
		sum += s.CollectAmount()
	}
	return sum
}

// TotalLeft — сколько останется долга после закрытия.
func (r Route) TotalLeft() Money {
	var sum Money
	for _, s := range r.Stops {
		sum += s.Left()
	}
	return sum
}

// ---------- Пользователи ----------

// Role — роль пользователя.
type Role string

const (
	RoleOwner   Role = "owner"   // владелец: видит и меняет всё
	RoleCourier Role = "courier" // курьер: только свой маршрут
)

// Valid сообщает, известна ли роль.
func (r Role) Valid() bool { return r == RoleOwner || r == RoleCourier }

// Label — название роли для интерфейса.
func (r Role) Label() string {
	if r == RoleCourier {
		return "Курьер"
	}
	return "Владелец"
}

// User — пользователь CRM.
type User struct {
	ID          int64
	Login       string
	Role        Role
	CourierID   int64  // для курьера: какой он курьер
	CourierName string // только для чтения
	Active      bool
	CreatedAt   time.Time
}

// IsOwner — пользователь владелец.
func (u *User) IsOwner() bool { return u != nil && u.Role == RoleOwner }

// IsCourier — пользователь курьер.
func (u *User) IsCourier() bool { return u != nil && u.Role == RoleCourier }

// NormalizeLogin приводит логин к нижнему регистру без пробелов по краям.
func NormalizeLogin(login string) string { return strings.ToLower(strings.TrimSpace(login)) }

// ValidateLogin проверяет логин: 3–32 символа, латиница, цифры, точка, дефис, подчёркивание.
func ValidateLogin(login string) error {
	if n := len(login); n < 3 || n > 32 {
		return Invalid("логин должен быть от 3 до 32 символов")
	}
	for _, r := range login {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_') {
			return Invalid("в логине можно использовать только латинские буквы, цифры, точку, дефис и подчёркивание")
		}
	}
	return nil
}

// MinPasswordLen — минимальная длина пароля.
const MinPasswordLen = 6

// ValidatePassword проверяет новый пароль.
func ValidatePassword(password string) error {
	switch n := utf8.RuneCountInString(password); {
	case n < MinPasswordLen:
		return Invalid("пароль должен быть не короче %d символов", MinPasswordLen)
	case len(password) > 72: // ограничение bcrypt
		return Invalid("пароль слишком длинный (максимум 72 символа)")
	}
	return nil
}

// Validate проверяет нового пользователя (без пароля).
func (u User) Validate() error {
	if err := ValidateLogin(u.Login); err != nil {
		return err
	}
	if !u.Role.Valid() {
		return Invalid("выберите роль")
	}
	if u.Role == RoleCourier && u.CourierID <= 0 {
		return Invalid("для курьера выберите, какой это курьер")
	}
	return nil
}
