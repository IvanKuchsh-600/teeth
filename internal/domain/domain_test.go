package domain

import (
	"testing"
	"time"
)

func TestMoneyString(t *testing.T) {
	cases := map[Money]string{
		0:        "0 ₸",
		700:      "700 ₸",
		1100:     "1 100 ₸",
		11000:    "11 000 ₸",
		1234567:  "1 234 567 ₸",
		-2500:    "−2 500 ₸",
	}
	for in, want := range cases {
		if got := in.String(); got != want {
			t.Errorf("Money(%d).String() = %q, want %q", in, got, want)
		}
	}
}

func TestOrderTotals(t *testing.T) {
	o := Order{Items: []OrderItem{
		{ServiceName: "Цирконий", Quantity: 10, UnitPrice: 1100},
		{ServiceName: "Титан", Quantity: 3, UnitPrice: 700},
	}}
	if got := o.Total(); got != 13100 {
		t.Errorf("Total = %d, want 13100", got)
	}
	if got := o.Units(); got != 13 {
		t.Errorf("Units = %d, want 13", got)
	}
	if o.Paid() {
		t.Error("работа без оплат не должна считаться оплаченной")
	}
	o.PaidAmount = 13100
	if !o.Paid() {
		t.Error("Paid = false, want true")
	}
}

func TestNewOrderValidate(t *testing.T) {
	day := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	ok := NewOrder{TechnicianID: 1, ReceivedOn: day, Items: []NewOrderItem{{ServiceID: 1, Quantity: 10}}}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid order rejected: %v", err)
	}
	bad := []NewOrder{
		{ReceivedOn: day, Items: ok.Items},                                                    // нет техника
		{TechnicianID: 1, Items: ok.Items},                                                    // нет даты
		{TechnicianID: 1, ReceivedOn: day},                                                    // нет работ
		{TechnicianID: 1, ReceivedOn: day, Items: []NewOrderItem{{ServiceID: 1, Quantity: 0}}}, // всё по нулям
		{TechnicianID: 1, ReceivedOn: day, Items: []NewOrderItem{{ServiceID: 1, Quantity: -1}}},
		{TechnicianID: 1, ReceivedOn: day, Items: []NewOrderItem{{ServiceID: 1, Quantity: MaxUnitsPerItem + 1}}},
		{TechnicianID: 1, ReceivedOn: day, Items: []NewOrderItem{{ServiceID: 1, Quantity: 1}, {ServiceID: 1, Quantity: 2}}},
	}
	for i, n := range bad {
		if err := n.Validate(); err == nil {
			t.Errorf("case %d: expected validation error", i)
		}
	}
}

func TestPaidNowNeedsMethod(t *testing.T) {
	day := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	n := NewOrder{TechnicianID: 1, ReceivedOn: day, PaidNow: true, Items: []NewOrderItem{{ServiceID: 1, Quantity: 1}}}
	if err := n.Validate(); err == nil {
		t.Error("оплата без способа должна быть ошибкой")
	}
	n.Method = MethodKaspi
	if err := n.Validate(); err != nil {
		t.Errorf("оплата Kaspi отклонена: %v", err)
	}
}

func TestDueCutoff(t *testing.T) {
	asOf := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	if got := BillingImmediate.DueCutoff(asOf); !got.Equal(asOf) {
		t.Errorf("immediate cutoff = %v, want %v", got, asOf)
	}
	want := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if got := BillingMonthly.DueCutoff(asOf); !got.Equal(want) {
		t.Errorf("monthly cutoff = %v, want %v", got, want)
	}
}

func TestOverdueAndPending(t *testing.T) {
	cases := []struct {
		name                   string
		unpaid, due, credit    Money
		debt, overdue, pending Money
	}{
		// Вчерашние 3000 и сегодняшние 2000 не оплачены.
		{"старое и сегодняшнее", 5000, 3000, 0, 5000, 3000, 2000},
		// Не оплачена только сегодняшняя работа — ещё не должник.
		{"только сегодня", 2000, 0, 0, 2000, 0, 2000},
		// Всё оплачено.
		{"всё оплачено", 0, 0, 0, 0, 0, 0},
		// Аванс частично закрывает просроченное.
		{"аванс меньше долга", 5000, 3000, 1000, 4000, 2000, 2000},
		// Аванс больше долга.
		{"аванс больше долга", 2000, 2000, 3000, -1000, 0, 0},
	}
	for _, c := range cases {
		b := TechnicianBalance{Unpaid: c.unpaid, UnpaidDue: c.due, Credit: c.credit}
		if b.Debt() != c.debt || b.Overdue() != c.overdue || b.Pending() != c.pending {
			t.Errorf("%s: debt/overdue/pending = %d/%d/%d, want %d/%d/%d",
				c.name, b.Debt(), b.Overdue(), b.Pending(), c.debt, c.overdue, c.pending)
		}
	}
}

func TestNextWorkday(t *testing.T) {
	d := func(day int) time.Time { return time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC) }
	// 10.12.2026 — четверг.
	cases := map[int]int{
		10: 11, // чт → пт
		11: 14, // пт → пн
		12: 14, // сб → пн
		13: 14, // вс → пн
		14: 15, // пн → вт
	}
	for in, want := range cases {
		if got := NextWorkday(d(in)); !got.Equal(d(want)) {
			t.Errorf("NextWorkday(%d) = %v, want %d", in, got, want)
		}
	}
	if got := RouteDay(d(12)); !got.Equal(d(14)) {
		t.Errorf("RouteDay(сб) = %v, want пн 14", got)
	}
	if got := PrevWorkday(d(14)); !got.Equal(d(11)) {
		t.Errorf("PrevWorkday(пн) = %v, want пт 11", got)
	}
}

func TestRouteStopCollect(t *testing.T) {
	today := []RouteDebt{{Left: 10000}}
	cases := []struct {
		name   string
		mark   *StopMark
		amount Money
		method PaymentMethod
		left   Money
	}{
		{"без отметки — наличные", nil, 10000, MethodCash, 0},
		{"kaspi", &StopMark{Kind: MarkKaspi}, 10000, MethodKaspi, 0},
		{"не отдал", &StopMark{Kind: MarkNotPaid}, 0, "", 10000},
		{"часть", &StopMark{Kind: MarkPartial, Amount: 4000, Method: MethodCash}, 4000, MethodCash, 6000},
		{"часть больше долга", &StopMark{Kind: MarkPartial, Amount: 15000, Method: MethodKaspi}, 10000, MethodKaspi, 0},
	}
	for _, c := range cases {
		s := RouteStop{Today: today, Mark: c.mark}
		amount, method := s.Collect()
		if amount != c.amount || method != c.method || s.Left() != c.left {
			t.Errorf("%s: collect %d %q left %d, want %d %q %d", c.name, amount, method, s.Left(), c.amount, c.method, c.left)
		}
	}
	if a, _ := (RouteStop{}).Collect(); a != 0 {
		t.Error("без долга ничего не забираем")
	}
}

func TestRouteStopDebts(t *testing.T) {
	s := RouteStop{
		Today: []RouteDebt{{Left: 3000}},
		Debts: []RouteDebt{{Left: 1000}, {Left: 2000, PaidBy: MethodKaspi}, {Left: 4000}},
	}
	if s.OldDebt() != 7000 || s.Due() != 10000 {
		t.Errorf("OldDebt %d Due %d", s.OldDebt(), s.Due())
	}
	// Сегодня — наличными по умолчанию, из старых долгов отмечен только один.
	if s.CollectAmount() != 5000 || s.Left() != 5000 || s.DebtsMarked() != 1 {
		t.Errorf("collect %d left %d marked %d", s.CollectAmount(), s.Left(), s.DebtsMarked())
	}
}

func TestMapURL(t *testing.T) {
	pasted := "Магжан, стоматология\nулица Абая, 10\nhttps://go.2gis.com/abc123 "
	if got := ExtractURL(pasted); got != "https://go.2gis.com/abc123" {
		t.Errorf("ExtractURL = %q", got)
	}
	tech := Technician{Name: "Магжан", Billing: BillingImmediate, MapURL: pasted}
	tech.Normalize()
	if err := tech.Validate(); err != nil || !tech.Is2GIS() {
		t.Errorf("ссылка 2ГИС: %v, 2gis=%v", err, tech.Is2GIS())
	}
	bad := Technician{Name: "X", Billing: BillingImmediate, MapURL: "javascript:alert(1)"}
	bad.Normalize()
	if bad.Validate() == nil {
		t.Error("javascript: не должна проходить")
	}
}

func TestUserValidation(t *testing.T) {
	if err := ValidateLogin("ivan.k-1"); err != nil {
		t.Errorf("ivan.k-1: %v", err)
	}
	for _, bad := range []string{"ab", "Иван", "ivan k", "a/b"} {
		if ValidateLogin(bad) == nil {
			t.Errorf("логин %q должен быть неверным", bad)
		}
	}
	if ValidatePassword("12345") == nil || ValidatePassword("123456") != nil {
		t.Error("минимальная длина пароля 6")
	}
	if (User{Login: "kur1", Role: RoleCourier}).Validate() == nil {
		t.Error("курьеру нужен courier_id")
	}
	if (User{Login: "boss", Role: RoleOwner}).Validate() != nil {
		t.Error("владелец без курьера допустим")
	}
}

func TestMonthRange(t *testing.T) {
	from, to := MonthRange(time.Date(2026, 2, 15, 0, 0, 0, 0, time.UTC))
	if from.Day() != 1 || to.Day() != 28 || to.Month() != time.February {
		t.Errorf("MonthRange = %v..%v", from, to)
	}
}
