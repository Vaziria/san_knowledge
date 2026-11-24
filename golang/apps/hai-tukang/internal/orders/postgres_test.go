package orders

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/wargasipil/hai-tukang/internal/accounts"
	"github.com/wargasipil/hai-tukang/internal/db"
	"github.com/wargasipil/hai-tukang/internal/photos"
	"github.com/wargasipil/hai-tukang/internal/stores"
	"gorm.io/gorm"
)

// told records the events the service tells about.
type told struct {
	mu     sync.Mutex
	events []string
}

func (b *told) Notify(_ context.Context, o Order, e Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.events = append(b.events, fmt.Sprintf("%d:%s", o.ID, e))
}

func (b *told) of(id int64) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []string{}
	for _, e := range b.events {
		var got int64
		var name string
		fmt.Sscanf(e, "%d:%s", &got, &name)
		if got == id {
			out = append(out, name)
		}
	}
	return out
}

type fixture struct {
	t      *testing.T
	pool   *gorm.DB
	shop   *stores.Service
	now    time.Time
	run    string
	clock  func() time.Time
	orders *Service
	told   *told
}

func setUp(t *testing.T) *fixture {
	dsn := os.Getenv("HAI_TUKANG_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set HAI_TUKANG_TEST_DATABASE_URL to a disposable Hai Tukang test database")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(pool) }) // after the accounts' clean-up
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, pool: pool, now: time.Now().Truncate(time.Second), run: fmt.Sprintf("%08d", time.Now().UnixNano()%100_000_000), told: &told{}}
	f.clock = func() time.Time { return f.now }
	f.shop = stores.NewService(stores.NewPostgresStore(pool), photos.Disk{Dir: t.TempDir()}).WithClock(f.clock)
	f.orders = NewService(NewPostgresStore(pool)).WithClock(f.clock).WithNotifier(f.told)
	return f
}

func (f *fixture) account(role accounts.Role, prefix, name string) accounts.Account {
	f.t.Helper()
	var id int64
	phone := "+62" + prefix + f.run
	if err := f.pool.Raw(`INSERT INTO accounts (role, full_name, phone, password_hash, created_at) VALUES (?, ?, ?, 'x', ?) RETURNING id`,
		string(role), name, phone, f.now).Scan(&id).Error; err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { f.pool.Exec(`DELETE FROM accounts WHERE id = ?`, id) })
	return accounts.Account{ID: id, Role: role, FullName: name, Phone: phone}
}

func (f *fixture) store(prefix, name string, p stores.Profile) accounts.Account {
	f.t.Helper()
	a := f.account(accounts.RoleStore, prefix, name)
	p.Name, p.Area, p.Address = name, "Kota Pesan "+f.run, "Jl. Toko 1"
	if _, err := f.shop.SaveProfile(context.Background(), a, p); err != nil {
		f.t.Fatal(err)
	}
	return a
}

func (f *fixture) product(store accounts.Account, name string, price int64, available bool) int64 {
	f.t.Helper()
	p, err := f.shop.SaveProduct(context.Background(), store, 0, stores.ProductInput{Name: name, Service: "pipa", Price: price, Unit: "pcs", Available: available})
	if err != nil {
		f.t.Fatal(err)
	}
	return p.ID
}

func TestOrdersInPostgres(t *testing.T) {
	f := setUp(t)
	ctx := context.Background()
	toko := f.store("861", "Toko Sinar", stores.Profile{Pickup: true, Delivers: true, DeliveryFee: 10000})
	lain := f.store("862", "Toko Lain", stores.Profile{Pickup: true})
	ayu := f.account(accounts.RoleCustomer, "863", "Ayu")
	made := f.account(accounts.RoleRepairman, "864", "Pak Made")
	budi := f.account(accounts.RoleCustomer, "865", "Budi")
	pipa := f.product(toko, "Pipa PVC", 15000, true)
	lem := f.product(toko, "Lem pipa", 8000, true)
	kran := f.product(toko, "Kran", 35000, false)
	semen := f.product(lain, "Semen", 60000, true)

	place := func(buyer accounts.Account, o NewOrder) (Order, error) { return f.orders.Place(ctx, buyer, o) }
	delivery := func(lines ...LineInput) NewOrder {
		return NewOrder{StoreID: toko.ID, Handover: HandoverDelivery, Address: "Jl. Mawar 9", Note: "pagar hijau", Lines: lines}
	}

	// What cannot be ordered.
	for name, c := range map[string]struct {
		o    NewOrder
		want error
	}{
		"a sold-out product":      {delivery(LineInput{pipa, 1}, LineInput{kran, 1}), ErrProductUnavailable},
		"another store's product": {delivery(LineInput{semen, 1}), ErrProductUnavailable},
		"no such product":         {delivery(LineInput{-5, 1}), ErrProductUnavailable},
		"delivery it does not do": {NewOrder{StoreID: lain.ID, Handover: HandoverDelivery, Address: "Jl. Mawar 9", Lines: []LineInput{{semen, 1}}}, ErrHandoverUnavailable},
		"from no store":           {NewOrder{StoreID: -1, Handover: HandoverPickup, Lines: []LineInput{{pipa, 1}}}, ErrStoreUnavailable},
	} {
		if _, err := place(ayu, c.o); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}

	// Ayu orders 3 pipes and 2 glues for delivery; prices and the fee are
	// taken as listed now.
	order, err := place(ayu, delivery(LineInput{pipa, 3}, LineInput{lem, 2}))
	if err != nil {
		t.Fatal(err)
	}
	if order.Status != StatusPlaced || order.Total() != 3*15000+2*8000+10000 || len(order.Code) != codeLength ||
		order.StoreName != "Toko Sinar" || order.BuyerName != "Ayu" || order.BuyerPhone != ayu.Phone || order.Address != "Jl. Mawar 9" ||
		order.AnswerBy == nil || !order.AnswerBy.Equal(f.now.Add(AnswerWithin)) {
		t.Fatalf("placed = %+v", order)
	}
	if fmt.Sprint(f.told.of(order.ID)) != "[placed]" {
		t.Fatalf("told %v, want the store told it was placed", f.told.of(order.ID))
	}
	// A later price change does not change the order.
	if _, err := f.shop.SaveProduct(ctx, toko, pipa, stores.ProductInput{Name: "Pipa PVC", Service: "pipa", Price: 99000, Unit: "pcs", Available: true}); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.orders.Get(ctx, ayu, order.ID); got.Subtotal() != 61000 {
		t.Fatalf("after a price change, subtotal %d, want 61000", got.Subtotal())
	}

	// Only its buyer and its store see it.
	for name, a := range map[string]accounts.Account{"another buyer": budi, "another store": lain} {
		if _, err := f.orders.Get(ctx, a, order.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get by %s: %v, want ErrNotFound", name, err)
		}
	}
	if _, err := f.orders.Accept(ctx, lain, order.ID, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("another store accepting: %v, want ErrNotFound", err)
	}
	// The store itself refuses a change by the wrong party too.
	raw := NewPostgresStore(f.pool)
	for name, c := range map[string]Change{
		"another store": {From: []Status{StatusPlaced}, To: StatusRejected, StoreID: lain.ID, At: f.now},
		"another buyer": {From: []Status{StatusPlaced}, To: StatusCancelled, BuyerID: budi.ID, CancelledBy: PartyBuyer, At: f.now},
	} {
		if err := raw.Apply(ctx, order.ID, c); !errors.Is(err, ErrOrderChanged) {
			t.Errorf("Apply by %s: %v, want ErrOrderChanged", name, err)
		}
	}
	if list, _ := f.orders.StoreOrders(ctx, toko); len(list) != 1 || list[0].ID != order.ID {
		t.Fatalf("store's orders = %v", list)
	}
	if list, _ := f.orders.BuyerOrders(ctx, budi); len(list) != 0 {
		t.Fatalf("Budi's orders = %v, want none", list)
	}

	// The store accepts with the glue sold out: Ayu sees the new total and
	// confirms. Every line marked sold out is refused: that is a rejection.
	glue := order.Lines[1]
	if glue.Name != "Lem pipa" {
		t.Fatalf("lines = %+v, want in the order placed", order.Lines)
	}
	if _, err := f.orders.Accept(ctx, toko, order.ID, []int64{order.Lines[0].ID, glue.ID}); !errors.Is(err, ErrAllSoldOut) {
		t.Fatalf("all sold out: %v, want ErrAllSoldOut", err)
	}
	if _, err := f.orders.Accept(ctx, toko, order.ID, []int64{-3}); !errors.Is(err, ErrInvalidLine) {
		t.Fatalf("another order's line: %v, want ErrInvalidLine", err)
	}
	f.now = f.now.Add(time.Hour)
	changed, err := f.orders.Accept(ctx, toko, order.ID, []int64{glue.ID})
	if err != nil {
		t.Fatal(err)
	}
	if changed.Status != StatusChanged || !changed.Lines[1].SoldOut || changed.Total() != 45000+10000 || !changed.AnswerBy.Equal(f.now.Add(AnswerWithin)) {
		t.Fatalf("changed = %+v", changed)
	}
	if _, err := f.orders.MarkReady(ctx, toko, order.ID); !errors.Is(err, ErrOrderChanged) {
		t.Fatalf("ready before the buyer confirmed: %v, want ErrOrderChanged", err)
	}
	if _, err := f.orders.ConfirmChange(ctx, budi, order.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Budi confirming Ayu's order: %v", err)
	}
	accepted, err := f.orders.ConfirmChange(ctx, ayu, order.ID)
	if err != nil || accepted.Status != StatusAccepted || accepted.AnswerBy != nil {
		t.Fatalf("confirmed = %+v, %v", accepted, err)
	}
	ready, err := f.orders.MarkReady(ctx, toko, order.ID)
	if err != nil || ready.Status != StatusReady || ready.ReadyAt == nil {
		t.Fatalf("ready = %+v, %v", ready, err)
	}
	// Once ready, the buyer can no longer cancel; the store still can.
	if _, err := f.orders.Cancel(ctx, ayu, order.ID); !errors.Is(err, ErrOrderChanged) {
		t.Fatalf("buyer cancelling a ready order: %v, want ErrOrderChanged", err)
	}
	handed, err := f.orders.MarkHandedOver(ctx, toko, order.ID)
	if err != nil || handed.Status != StatusHandedOver {
		t.Fatalf("handed over = %+v, %v", handed, err)
	}
	received, err := f.orders.ConfirmReceived(ctx, ayu, order.ID)
	if err != nil || received.Status != StatusReceived || received.ReceivedAt == nil {
		t.Fatalf("received = %+v, %v", received, err)
	}
	if got := fmt.Sprint(f.told.of(order.ID)); got != "[placed changed change_confirmed ready handed_over received]" {
		t.Fatalf("told %s", got)
	}
	if _, err := f.orders.Cancel(ctx, toko, order.ID); !errors.Is(err, ErrOrderChanged) {
		t.Fatalf("cancelling a received order: %v, want ErrOrderChanged", err)
	}

	// Pak Made (a repairman) orders for pickup; the store rejects it.
	pickup, err := place(made, NewOrder{StoreID: toko.ID, Handover: HandoverPickup, Address: "ignored", Lines: []LineInput{{lem, 1}}})
	if err != nil || pickup.Total() != 8000 || pickup.Address != "" {
		t.Fatalf("pickup order = %+v, %v", pickup, err)
	}
	rejected, err := f.orders.Reject(ctx, toko, pickup.ID)
	if err != nil || rejected.Status != StatusRejected {
		t.Fatalf("rejected = %+v, %v", rejected, err)
	}
	if fmt.Sprint(f.told.of(pickup.ID)) != "[placed rejected]" {
		t.Fatalf("told %v", f.told.of(pickup.ID))
	}

	// Cancelling: the buyer before ready, the store until handed over.
	byBuyer, _ := place(ayu, delivery(LineInput{lem, 1}))
	if got, err := f.orders.Cancel(ctx, ayu, byBuyer.ID); err != nil || got.Status != StatusCancelled || got.CancelledBy != PartyBuyer {
		t.Fatalf("buyer's cancel = %+v, %v", got, err)
	}
	byStore, _ := place(ayu, delivery(LineInput{lem, 1}))
	f.orders.Accept(ctx, toko, byStore.ID, nil)
	f.orders.MarkReady(ctx, toko, byStore.ID)
	if got, err := f.orders.Cancel(ctx, toko, byStore.ID); err != nil || got.Status != StatusCancelled || got.CancelledBy != PartyStore {
		t.Fatalf("store's cancel = %+v, %v", got, err)
	}
	if fmt.Sprint(f.told.of(byBuyer.ID), f.told.of(byStore.ID)) != "[placed cancelled] [placed accepted ready cancelled]" {
		t.Fatalf("told %v %v", f.told.of(byBuyer.ID), f.told.of(byStore.ID))
	}

	// Unanswered for 24 hours, an order expires; so does a change the buyer
	// leaves unconfirmed. Handed over for 7 days, it is received.
	waiting, _ := place(ayu, delivery(LineInput{lem, 1}))
	f.now = f.now.Add(2 * time.Hour)
	unconfirmed, _ := place(ayu, delivery(LineInput{pipa, 1}, LineInput{lem, 1}))
	f.orders.Accept(ctx, toko, unconfirmed.ID, []int64{unconfirmed.Lines[1].ID})
	left, _ := place(made, NewOrder{StoreID: toko.ID, Handover: HandoverPickup, Lines: []LineInput{{lem, 1}}})
	f.orders.Accept(ctx, toko, left.ID, nil)
	f.orders.MarkReady(ctx, toko, left.ID)
	f.orders.MarkHandedOver(ctx, toko, left.ID)

	f.now = f.now.Add(AnswerWithin - 2*time.Hour - time.Second) // 1 s before the first expires
	if err := f.orders.ProcessDue(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.orders.Get(ctx, ayu, waiting.ID); got.Status != StatusPlaced {
		t.Fatalf("1 s early: %s, want still placed", got.Status)
	}
	f.now = f.now.Add(time.Second)
	// At its deadline it can no longer be answered, even before the job runs.
	if _, err := f.orders.Accept(ctx, toko, waiting.ID, nil); !errors.Is(err, ErrOrderChanged) {
		t.Fatalf("accepting at the deadline: %v, want ErrOrderChanged", err)
	}
	f.orders.ProcessDue(ctx)
	if got, _ := f.orders.Get(ctx, ayu, waiting.ID); got.Status != StatusExpired {
		t.Fatalf("after 24 hours: %s, want expired", got.Status)
	}
	if got, _ := f.orders.Get(ctx, ayu, unconfirmed.ID); got.Status != StatusChanged {
		t.Fatalf("the change, 22 hours on: %s, want still waiting", got.Status)
	}
	f.now = f.now.Add(2 * time.Hour)
	f.orders.ProcessDue(ctx)
	if got, _ := f.orders.Get(ctx, ayu, unconfirmed.ID); got.Status != StatusExpired {
		t.Fatalf("an unconfirmed change after 24 hours: %s, want expired", got.Status)
	}
	if got, _ := f.orders.Get(ctx, made, left.ID); got.Status != StatusHandedOver {
		t.Fatalf("handed over a day ago: %s, want still handed over", got.Status)
	}
	f.now = f.now.Add(ReceivedAfter)
	f.orders.ProcessDue(ctx)
	if got, _ := f.orders.Get(ctx, made, left.ID); got.Status != StatusReceived || got.ReceivedAt == nil {
		t.Fatalf("handed over 7 days ago: %+v, want received", got)
	}
	if fmt.Sprint(f.told.of(waiting.ID), f.told.of(unconfirmed.ID)) != "[placed expired] [placed changed expired]" {
		t.Fatalf("told %v %v", f.told.of(waiting.ID), f.told.of(unconfirmed.ID))
	}
	// Running it again tells nobody twice.
	f.orders.ProcessDue(ctx)
	if fmt.Sprint(f.told.of(waiting.ID), f.told.of(left.ID)) != "[placed expired] [placed accepted ready handed_over received]" {
		t.Fatalf("told %v %v", f.told.of(waiting.ID), f.told.of(left.ID))
	}

	// A hidden product, or a suspended store, cannot be ordered.
	f.pool.Exec(`UPDATE products SET hidden = true WHERE id = ?`, lem)
	if _, err := place(ayu, delivery(LineInput{lem, 1})); !errors.Is(err, ErrProductUnavailable) {
		t.Fatalf("a hidden product: %v", err)
	}
	f.pool.Exec(`INSERT INTO suspensions (account_id, number, starts_at, ends_at, closed) VALUES (?, 1, ?, ?, false)`, toko.ID, f.now.Add(-time.Minute), f.now.Add(time.Hour))
	if _, err := place(ayu, delivery(LineInput{pipa, 1})); !errors.Is(err, ErrStoreUnavailable) {
		t.Fatalf("a suspended store: %v", err)
	}
	// Its orders still go on.
	if list, err := f.orders.StoreOrders(ctx, toko); err != nil || len(list) != 7 {
		t.Fatalf("a suspended store's orders: %d, %v; want 7", len(list), err)
	}
}

// Answers from the same state at once: one wins, told once.
func TestOneAnswerWinsAtOnce(t *testing.T) {
	f := setUp(t)
	ctx := context.Background()
	toko := f.store("866", "Toko Cepat", stores.Profile{Pickup: true})
	ayu := f.account(accounts.RoleCustomer, "867", "Ayu")
	pipa := f.product(toko, "Pipa", 1000, true)
	// Warm the pool so the calls below really overlap.
	var warm sync.WaitGroup
	for i := 0; i < 8; i++ {
		warm.Add(1)
		go func() { defer warm.Done(); f.pool.Exec(`SELECT pg_sleep(0.05)`) }()
	}
	warm.Wait()
	for round := 0; round < 10; round++ {
		order, err := f.orders.Place(ctx, ayu, NewOrder{StoreID: toko.ID, Handover: HandoverPickup, Lines: []LineInput{{pipa, 1}}})
		if err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		errs := make([]error, 4)
		var wg sync.WaitGroup
		calls := []func() error{
			func() error { _, err := f.orders.Accept(ctx, toko, order.ID, nil); return err },
			func() error { _, err := f.orders.Reject(ctx, toko, order.ID); return err },
			func() error { _, err := f.orders.Accept(ctx, toko, order.ID, nil); return err },
			func() error { _, err := f.orders.Reject(ctx, toko, order.ID); return err },
		}
		for i, call := range calls {
			wg.Add(1)
			go func() { defer wg.Done(); <-start; errs[i] = call() }()
		}
		close(start)
		wg.Wait()
		won := 0
		for _, err := range errs {
			switch {
			case err == nil:
				won++
			case !errors.Is(err, ErrOrderChanged):
				t.Fatalf("round %d: %v", round, err)
			}
		}
		if told := f.told.of(order.ID); won != 1 || len(told) != 2 {
			t.Fatalf("round %d: %d calls won, told %v; want 1 and [placed <one>]", round, won, told)
		}
	}
}
