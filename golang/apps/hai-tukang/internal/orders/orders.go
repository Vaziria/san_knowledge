// Package orders is buying materials from a partner store (acceptance
// HT-016). A customer or a repairman orders one store's products, for
// pickup or for the store's delivery, at the prices listed when ordering.
// The store accepts, rejects, or marks single lines sold out (the buyer
// then confirms the new total or cancels); it makes the order ready (for
// pickup, or out for delivery) and hands it over; the buyer confirms
// receiving it. Payment is between them, outside the app.
//
// An order the store has not answered within AnswerWithin expires, as does
// a change the buyer leaves unconfirmed; one handed over ReceivedAfter ago
// counts as received. Every change is told to the other side.
package orders

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wargasipil/hai-tukang/internal/accounts"
)

type Status string

const (
	// StatusPlaced waits for the store.
	StatusPlaced Status = "placed"
	// StatusChanged: the store marked lines sold out; it waits for the buyer.
	StatusChanged  Status = "changed"
	StatusAccepted Status = "accepted"
	// StatusReady: ready for pickup, or out for delivery.
	StatusReady Status = "ready"
	// StatusHandedOver: the store says it was picked up or delivered.
	StatusHandedOver Status = "handed_over"
	StatusReceived   Status = "received"
	StatusRejected   Status = "rejected"
	StatusCancelled  Status = "cancelled"
	StatusExpired    Status = "expired"
)

type Handover string

const (
	HandoverPickup   Handover = "pickup"
	HandoverDelivery Handover = "delivery"
)

// Party is who cancelled.
type Party string

const (
	PartyBuyer Party = "buyer"
	PartyStore Party = "store"
)

const (
	MaxLines    = 50
	MaxQuantity = 9999
	// AnswerWithin is how long a placed order waits for the store, and a
	// changed one for the buyer.
	AnswerWithin = 24 * time.Hour
	// ReceivedAfter: an order handed over this long ago is received.
	ReceivedAfter = 7 * 24 * time.Hour
	MinAddress    = 5
	MaxAddress    = 300
	MaxNote       = 200
)

var (
	ErrNotBuyer            = errors.New("only customers and repairmen order materials")
	ErrNotStore            = errors.New("only the store can do this")
	ErrNotFound            = errors.New("no such order")
	ErrInvalidLines        = errors.New("an order has 1 to 50 products")
	ErrInvalidQuantity     = errors.New("a quantity is 1 to 9999")
	ErrInvalidLine         = errors.New("that line is not in this order")
	ErrStoreUnavailable    = errors.New("this store is not taking orders")
	ErrProductUnavailable  = errors.New("a product is sold out or no longer sold by this store")
	ErrHandoverUnavailable = errors.New("this store does not offer that way of getting the order")
	ErrInvalidAddress      = errors.New("a delivery address is 5 to 300 characters")
	ErrInvalidNote         = errors.New("a note is at most 200 characters")
	ErrAllSoldOut          = errors.New("every line sold out: reject the order instead")
	ErrOrderChanged        = errors.New("the order is no longer in a state that allows this")
)

// Event is a change the other side is told about.
type Event string

const (
	EventPlaced          Event = "placed"           // to the store
	EventAccepted        Event = "accepted"         // to the buyer
	EventChanged         Event = "changed"          // to the buyer: lines sold out, confirm
	EventChangeConfirmed Event = "change_confirmed" // to the store
	EventRejected        Event = "rejected"         // to the buyer
	EventCancelled       Event = "cancelled"        // to the side that did not cancel
	EventReady           Event = "ready"            // to the buyer
	EventHandedOver      Event = "handed_over"      // to the buyer
	EventReceived        Event = "received"         // to the store
	EventExpired         Event = "expired"          // to the buyer
)

// Notifier tells people about order events. It must not block.
type Notifier interface {
	Notify(ctx context.Context, o Order, e Event)
}

type nopNotifier struct{}

func (nopNotifier) Notify(context.Context, Order, Event) {}

type LineInput struct {
	ProductID int64
	Quantity  int
}

// NewOrder is what a buyer orders.
type NewOrder struct {
	StoreID  int64
	Lines    []LineInput
	Handover Handover
	// Address and Note: where to deliver; Note is also for pickup.
	Address, Note string
}

// Line is one product of an order, as it was listed when ordered.
type Line struct {
	ID        int64
	ProductID int64 // 0 once the store deleted the product
	Name      string
	Unit      string
	Price     int64
	Quantity  int
	SoldOut   bool
	PhotoKey  string // the product's first photo now, if any
}

type Order struct {
	ID   int64
	Code string

	StoreID                                     int64
	StoreName, StorePhone, StoreArea, StoreAddr string

	BuyerID               int64
	BuyerName, BuyerPhone string
	BuyerRole             accounts.Role

	Handover      Handover
	Address, Note string
	DeliveryFee   int64

	Status      Status
	CancelledBy Party
	Lines       []Line

	CreatedAt, UpdatedAt time.Time
	// AnswerBy is when a placed or changed order expires.
	AnswerBy                          *time.Time
	ReadyAt, HandedOverAt, ReceivedAt *time.Time
}

// Subtotal is the lines not sold out.
func (o Order) Subtotal() int64 {
	var sum int64
	for _, l := range o.Lines {
		if !l.SoldOut {
			sum += l.Price * int64(l.Quantity)
		}
	}
	return sum
}

// Total adds the delivery fee to a delivery.
func (o Order) Total() int64 {
	if o.Handover == HandoverDelivery {
		return o.Subtotal() + o.DeliveryFee
	}
	return o.Subtotal()
}

// Sellable is a product customers may order now.
type Sellable struct {
	ID         int64
	Name, Unit string
	Price      int64
	Available  bool
}

// StoreTerms is how a store hands orders over.
type StoreTerms struct {
	Pickup, Delivers bool
	DeliveryFee      int64
}

// Change is a transition: from one of From to To, with what else it sets.
type Change struct {
	From []Status
	To   Status
	// Party: the store (StoreID) or the buyer (BuyerID) making it.
	StoreID, BuyerID int64
	At               time.Time
	AnswerBy         *time.Time
	SoldOut          []int64
	CancelledBy      Party
}

type Store interface {
	// Terms is a store taking orders now (not suspended, with a profile);
	// ErrStoreUnavailable otherwise.
	Terms(ctx context.Context, storeID int64, at time.Time) (StoreTerms, error)
	// Sellable is those of ids the store sells and customers may see now.
	Sellable(ctx context.Context, storeID int64, ids []int64, at time.Time) (map[int64]Sellable, error)
	// Create keeps a new order with a unique code; it returns the order's id.
	Create(ctx context.Context, o Order) (int64, error)
	Get(ctx context.Context, id int64) (Order, error)
	ForBuyer(ctx context.Context, buyerID int64) ([]Order, error)
	ForStore(ctx context.Context, storeID int64) ([]Order, error)
	// Apply makes c to order id only if it is in one of c.From (and the
	// party's); ErrOrderChanged otherwise.
	Apply(ctx context.Context, id int64, c Change) error
	// Expire ends placed and changed orders past their AnswerBy; Receive
	// marks received those handed over before handedBefore. Both return the
	// orders changed.
	Expire(ctx context.Context, at time.Time) ([]int64, error)
	Receive(ctx context.Context, handedBefore, at time.Time) ([]int64, error)
}

type Service struct {
	store    Store
	notifier Notifier
	now      func() time.Time
}

func NewService(store Store) *Service {
	return &Service{store: store, notifier: nopNotifier{}, now: time.Now}
}

// WithClock is the service with another clock, for tests.
func (s *Service) WithClock(now func() time.Time) *Service {
	c := *s
	c.now = now
	return &c
}

func (s *Service) WithNotifier(n Notifier) *Service {
	c := *s
	c.notifier = n
	return &c
}

func isBuyer(a accounts.Account) bool {
	return a.Role == accounts.RoleCustomer || a.Role == accounts.RoleRepairman
}

func tidy(s string) string { return strings.Join(strings.Fields(s), " ") }

// NormalizeOrder checks an order's shape: lines (the same product twice is
// one line), the way of getting it, the address of a delivery.
func NormalizeOrder(o NewOrder) (NewOrder, error) {
	lines := []LineInput{}
	at := map[int64]int{}
	for _, l := range o.Lines {
		if l.Quantity < 1 || l.Quantity > MaxQuantity {
			return NewOrder{}, ErrInvalidQuantity
		}
		if i, ok := at[l.ProductID]; ok {
			lines[i].Quantity += l.Quantity
			if lines[i].Quantity > MaxQuantity {
				return NewOrder{}, ErrInvalidQuantity
			}
			continue
		}
		at[l.ProductID] = len(lines)
		lines = append(lines, l)
	}
	if len(lines) < 1 || len(lines) > MaxLines {
		return NewOrder{}, ErrInvalidLines
	}
	o.Lines = lines
	o.Note = tidy(o.Note)
	if utf8.RuneCountInString(o.Note) > MaxNote {
		return NewOrder{}, ErrInvalidNote
	}
	switch o.Handover {
	case HandoverPickup:
		o.Address = ""
	case HandoverDelivery:
		o.Address = tidy(o.Address)
		if n := utf8.RuneCountInString(o.Address); n < MinAddress || n > MaxAddress {
			return NewOrder{}, ErrInvalidAddress
		}
	default:
		return NewOrder{}, ErrHandoverUnavailable
	}
	return o, nil
}

// Place makes a buyer's order, at the prices listed now.
func (s *Service) Place(ctx context.Context, buyer accounts.Account, in NewOrder) (Order, error) {
	if !isBuyer(buyer) {
		return Order{}, ErrNotBuyer
	}
	in, err := NormalizeOrder(in)
	if err != nil {
		return Order{}, err
	}
	now := s.now()
	terms, err := s.store.Terms(ctx, in.StoreID, now)
	if err != nil {
		return Order{}, err
	}
	if in.Handover == HandoverPickup && !terms.Pickup || in.Handover == HandoverDelivery && !terms.Delivers {
		return Order{}, ErrHandoverUnavailable
	}
	ids := make([]int64, len(in.Lines))
	for i, l := range in.Lines {
		ids[i] = l.ProductID
	}
	sellable, err := s.store.Sellable(ctx, in.StoreID, ids, now)
	if err != nil {
		return Order{}, err
	}
	o := Order{
		StoreID: in.StoreID, BuyerID: buyer.ID, Handover: in.Handover, Address: in.Address, Note: in.Note,
		Status: StatusPlaced, CreatedAt: now, UpdatedAt: now,
	}
	answerBy := now.Add(AnswerWithin)
	o.AnswerBy = &answerBy
	if in.Handover == HandoverDelivery {
		o.DeliveryFee = terms.DeliveryFee
	}
	for _, l := range in.Lines {
		p, ok := sellable[l.ProductID]
		if !ok || !p.Available {
			return Order{}, ErrProductUnavailable
		}
		o.Lines = append(o.Lines, Line{ProductID: p.ID, Name: p.Name, Unit: p.Unit, Price: p.Price, Quantity: l.Quantity})
	}
	id, err := s.store.Create(ctx, o)
	if err != nil {
		return Order{}, err
	}
	return s.told(ctx, id, EventPlaced)
}

// told reads the order back and tells the other side about e.
func (s *Service) told(ctx context.Context, id int64, e Event) (Order, error) {
	o, err := s.store.Get(ctx, id)
	if err != nil {
		return Order{}, err
	}
	s.notifier.Notify(ctx, o, e)
	return o, nil
}

func (s *Service) BuyerOrders(ctx context.Context, a accounts.Account) ([]Order, error) {
	if !isBuyer(a) {
		return nil, ErrNotBuyer
	}
	return s.store.ForBuyer(ctx, a.ID)
}

// StoreOrders are the store's orders, those waiting for it first.
func (s *Service) StoreOrders(ctx context.Context, a accounts.Account) ([]Order, error) {
	if a.Role != accounts.RoleStore {
		return nil, ErrNotStore
	}
	return s.store.ForStore(ctx, a.ID)
}

// Get is an order its buyer or its store asks for.
func (s *Service) Get(ctx context.Context, a accounts.Account, id int64) (Order, error) {
	o, err := s.store.Get(ctx, id)
	if err != nil {
		return Order{}, err
	}
	if !(a.Role == accounts.RoleStore && o.StoreID == a.ID || isBuyer(a) && o.BuyerID == a.ID) {
		return Order{}, ErrNotFound
	}
	return o, nil
}

// byStore makes a change the store makes.
func (s *Service) byStore(ctx context.Context, a accounts.Account, id int64, c Change, e Event) (Order, error) {
	if a.Role != accounts.RoleStore {
		return Order{}, ErrNotStore
	}
	if _, err := s.Get(ctx, a, id); err != nil {
		return Order{}, err
	}
	c.StoreID, c.At = a.ID, s.now()
	if err := s.store.Apply(ctx, id, c); err != nil {
		return Order{}, err
	}
	return s.told(ctx, id, e)
}

// byBuyer makes a change the buyer makes.
func (s *Service) byBuyer(ctx context.Context, a accounts.Account, id int64, c Change, e Event) (Order, error) {
	if !isBuyer(a) {
		return Order{}, ErrNotBuyer
	}
	if _, err := s.Get(ctx, a, id); err != nil {
		return Order{}, err
	}
	c.BuyerID, c.At = a.ID, s.now()
	if err := s.store.Apply(ctx, id, c); err != nil {
		return Order{}, err
	}
	return s.told(ctx, id, e)
}

// Accept is the store taking a placed order; with lines sold out, the
// buyer confirms the new total first.
func (s *Service) Accept(ctx context.Context, a accounts.Account, id int64, soldOut []int64) (Order, error) {
	if a.Role != accounts.RoleStore {
		return Order{}, ErrNotStore
	}
	o, err := s.Get(ctx, a, id)
	if err != nil {
		return Order{}, err
	}
	marked := map[int64]bool{}
	for _, lineID := range soldOut {
		found := false
		for _, l := range o.Lines {
			found = found || l.ID == lineID
		}
		if !found {
			return Order{}, ErrInvalidLine
		}
		marked[lineID] = true
	}
	if len(marked) == len(o.Lines) {
		return Order{}, ErrAllSoldOut
	}
	if len(marked) == 0 {
		return s.byStore(ctx, a, id, Change{From: []Status{StatusPlaced}, To: StatusAccepted}, EventAccepted)
	}
	answerBy := s.now().Add(AnswerWithin)
	lines := make([]int64, 0, len(marked))
	for lineID := range marked {
		lines = append(lines, lineID)
	}
	return s.byStore(ctx, a, id, Change{From: []Status{StatusPlaced}, To: StatusChanged, SoldOut: lines, AnswerBy: &answerBy}, EventChanged)
}

func (s *Service) Reject(ctx context.Context, a accounts.Account, id int64) (Order, error) {
	return s.byStore(ctx, a, id, Change{From: []Status{StatusPlaced}, To: StatusRejected}, EventRejected)
}

func (s *Service) MarkReady(ctx context.Context, a accounts.Account, id int64) (Order, error) {
	return s.byStore(ctx, a, id, Change{From: []Status{StatusAccepted}, To: StatusReady}, EventReady)
}

func (s *Service) MarkHandedOver(ctx context.Context, a accounts.Account, id int64) (Order, error) {
	return s.byStore(ctx, a, id, Change{From: []Status{StatusReady}, To: StatusHandedOver}, EventHandedOver)
}

// ConfirmChange is the buyer agreeing to the total without the sold-out lines.
func (s *Service) ConfirmChange(ctx context.Context, a accounts.Account, id int64) (Order, error) {
	return s.byBuyer(ctx, a, id, Change{From: []Status{StatusChanged}, To: StatusAccepted}, EventChangeConfirmed)
}

func (s *Service) ConfirmReceived(ctx context.Context, a accounts.Account, id int64) (Order, error) {
	return s.byBuyer(ctx, a, id, Change{From: []Status{StatusReady, StatusHandedOver}, To: StatusReceived}, EventReceived)
}

// Cancel: the buyer before the order is ready; the store until it is
// handed over (an order not collected, or that could not be delivered).
func (s *Service) Cancel(ctx context.Context, a accounts.Account, id int64) (Order, error) {
	switch {
	case isBuyer(a):
		return s.byBuyer(ctx, a, id, Change{From: []Status{StatusPlaced, StatusChanged, StatusAccepted}, To: StatusCancelled, CancelledBy: PartyBuyer}, EventCancelled)
	case a.Role == accounts.RoleStore:
		return s.byStore(ctx, a, id, Change{From: []Status{StatusPlaced, StatusChanged, StatusAccepted, StatusReady}, To: StatusCancelled, CancelledBy: PartyStore}, EventCancelled)
	}
	return Order{}, ErrNotFound
}

// ProcessDue expires unanswered orders and marks received those handed
// over ReceivedAfter ago, telling each once. The server runs it every
// minute.
func (s *Service) ProcessDue(ctx context.Context) error {
	now := s.now()
	expired, err := s.store.Expire(ctx, now)
	if err != nil {
		return err
	}
	for _, id := range expired {
		s.told(ctx, id, EventExpired)
	}
	received, err := s.store.Receive(ctx, now.Add(-ReceivedAfter), now)
	if err != nil {
		return err
	}
	for _, id := range received {
		s.told(ctx, id, EventReceived)
	}
	return nil
}

// codeAlphabet leaves out letters and digits easily mistaken for others
// (0/O, 1/I/L, 2/Z, 5/S, 8/B).
const (
	codeAlphabet = "ACDEFGHJKMNPQRTUVWXY34679"
	codeLength   = 6
)

// newCode is an order's short code, shown at the store.
func newCode() string {
	b := make([]byte, codeLength)
	n := big.NewInt(int64(len(codeAlphabet)))
	for i := range b {
		r, err := rand.Int(rand.Reader, n)
		if err != nil {
			panic(err)
		}
		b[i] = codeAlphabet[r.Int64()]
	}
	return string(b)
}
