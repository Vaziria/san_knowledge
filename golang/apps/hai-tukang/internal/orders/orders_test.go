package orders

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/wargasipil/hai-tukang/internal/accounts"
)

func TestNormalizeOrder(t *testing.T) {
	got, err := NormalizeOrder(NewOrder{
		StoreID: 7, Handover: HandoverDelivery, Address: "  Jl.  Mawar   9 ", Note: "  pagar hijau ",
		Lines: []LineInput{{ProductID: 3, Quantity: 2}, {ProductID: 5, Quantity: 1}, {ProductID: 3, Quantity: 4}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The same product twice is one line, quantities added, in first order.
	if fmt.Sprint(got.Lines) != "[{3 6} {5 1}]" || got.Address != "Jl. Mawar 9" || got.Note != "pagar hijau" {
		t.Fatalf("NormalizeOrder = %+v", got)
	}
	// Pickup keeps no address.
	if got, err := NormalizeOrder(NewOrder{StoreID: 7, Handover: HandoverPickup, Address: "Jl. Mawar 9", Lines: []LineInput{{ProductID: 3, Quantity: 1}}}); err != nil || got.Address != "" {
		t.Fatalf("pickup = %+v, %v; want no address", got, err)
	}
	many := make([]LineInput, MaxLines+1)
	for i := range many {
		many[i] = LineInput{ProductID: int64(i + 1), Quantity: 1}
	}
	ok := NewOrder{StoreID: 7, Handover: HandoverDelivery, Address: "Jl. Mawar 9", Lines: []LineInput{{ProductID: 3, Quantity: 1}}}
	for _, c := range []struct {
		name   string
		change func(*NewOrder)
		want   error
	}{
		{"no lines", func(o *NewOrder) { o.Lines = nil }, ErrInvalidLines},
		{"51 lines", func(o *NewOrder) { o.Lines = many }, ErrInvalidLines},
		{"quantity 0", func(o *NewOrder) { o.Lines = []LineInput{{ProductID: 3}} }, ErrInvalidQuantity},
		{"quantity 10000", func(o *NewOrder) { o.Lines = []LineInput{{ProductID: 3, Quantity: MaxQuantity + 1}} }, ErrInvalidQuantity},
		{"added past 9999", func(o *NewOrder) {
			o.Lines = []LineInput{{ProductID: 3, Quantity: MaxQuantity}, {ProductID: 3, Quantity: 1}}
		}, ErrInvalidQuantity},
		{"no handover", func(o *NewOrder) { o.Handover = "" }, ErrHandoverUnavailable},
		{"no address", func(o *NewOrder) { o.Address = " Jl " }, ErrInvalidAddress},
		{"long address", func(o *NewOrder) { o.Address = strings.Repeat("a", 301) }, ErrInvalidAddress},
		{"long note", func(o *NewOrder) { o.Note = strings.Repeat("a", 201) }, ErrInvalidNote},
	} {
		o := ok
		c.change(&o)
		if _, err := NormalizeOrder(o); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}

func TestTotals(t *testing.T) {
	o := Order{Handover: HandoverDelivery, DeliveryFee: 10000, Lines: []Line{
		{Price: 15000, Quantity: 3}, {Price: 40000, Quantity: 1, SoldOut: true}, {Price: 2500, Quantity: 4},
	}}
	if o.Subtotal() != 55000 || o.Total() != 65000 {
		t.Fatalf("subtotal %d, total %d; want 55000, 65000 (sold out left out, fee added)", o.Subtotal(), o.Total())
	}
	o.Handover = HandoverPickup
	if o.Total() != 55000 {
		t.Fatalf("pickup total %d, want no delivery fee", o.Total())
	}
}

// Who may do what is checked before anything reaches the database.
func TestRolesAreCheckedFirst(t *testing.T) {
	s := NewService(nil) // a nil store panics if reached
	ctx := context.Background()
	order := NewOrder{StoreID: 7, Handover: HandoverPickup, Lines: []LineInput{{ProductID: 3, Quantity: 1}}}
	check := func(name string, want error, call func() error) {
		t.Helper()
		defer func() {
			if recover() != nil {
				t.Errorf("%s reached the store", name)
			}
		}()
		if err := call(); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
	}
	for _, role := range []accounts.Role{accounts.RoleStore, accounts.RoleAdmin} {
		a := accounts.Account{ID: 1, Role: role}
		check("Place by a "+string(role), ErrNotBuyer, func() error { _, err := s.Place(ctx, a, order); return err })
		check("BuyerOrders by a "+string(role), ErrNotBuyer, func() error { _, err := s.BuyerOrders(ctx, a); return err })
	}
	for _, role := range []accounts.Role{accounts.RoleCustomer, accounts.RoleRepairman, accounts.RoleAdmin} {
		a := accounts.Account{ID: 1, Role: role}
		check("StoreOrders by a "+string(role), ErrNotStore, func() error { _, err := s.StoreOrders(ctx, a); return err })
		check("Accept by a "+string(role), ErrNotStore, func() error { _, err := s.Accept(ctx, a, 1, nil); return err })
		check("Reject by a "+string(role), ErrNotStore, func() error { _, err := s.Reject(ctx, a, 1); return err })
		check("MarkReady by a "+string(role), ErrNotStore, func() error { _, err := s.MarkReady(ctx, a, 1); return err })
		check("MarkHandedOver by a "+string(role), ErrNotStore, func() error { _, err := s.MarkHandedOver(ctx, a, 1); return err })
	}
	for _, role := range []accounts.Role{accounts.RoleStore, accounts.RoleAdmin} {
		a := accounts.Account{ID: 1, Role: role}
		check("ConfirmChange by a "+string(role), ErrNotBuyer, func() error { _, err := s.ConfirmChange(ctx, a, 1); return err })
		check("ConfirmReceived by a "+string(role), ErrNotBuyer, func() error { _, err := s.ConfirmReceived(ctx, a, 1); return err })
	}
	check("Cancel by an admin", ErrNotFound, func() error {
		_, err := s.Cancel(ctx, accounts.Account{ID: 1, Role: accounts.RoleAdmin}, 1)
		return err
	})
}

func TestCodes(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 2000; i++ {
		c := newCode()
		if len(c) != codeLength || strings.Trim(c, codeAlphabet) != "" {
			t.Fatalf("code %q, want %d of %q", c, codeLength, codeAlphabet)
		}
		seen[c] = true
	}
	if len(seen) < 1990 {
		t.Fatalf("%d different codes in 2000", len(seen))
	}
}
