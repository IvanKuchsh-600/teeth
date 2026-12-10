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

func TestMonthRange(t *testing.T) {
	from, to := MonthRange(time.Date(2026, 2, 15, 0, 0, 0, 0, time.UTC))
	if from.Day() != 1 || to.Day() != 28 || to.Month() != time.February {
		t.Errorf("MonthRange = %v..%v", from, to)
	}
}
