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
	o.PaidOnReceipt = 13100
	if !o.PaidImmediately() {
		t.Error("PaidImmediately = false, want true")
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

func TestMonthRange(t *testing.T) {
	from, to := MonthRange(time.Date(2026, 2, 15, 0, 0, 0, 0, time.UTC))
	if from.Day() != 1 || to.Day() != 28 || to.Month() != time.February {
		t.Errorf("MonthRange = %v..%v", from, to)
	}
}
