package orders

import (
	"context"
	"fmt"
	"time"

	"github.com/wargasipil/hai-tukang/internal/accounts"
	"gorm.io/gorm"
)

type PostgresStore struct{ db *gorm.DB }

func NewPostgresStore(gdb *gorm.DB) *PostgresStore { return &PostgresStore{db: gdb} }

func (s *PostgresStore) Terms(ctx context.Context, storeID int64, at time.Time) (StoreTerms, error) {
	var rows []StoreTerms
	err := s.db.WithContext(ctx).Raw(`
		SELECT s.pickup, s.delivers, s.delivery_fee
		FROM store_profiles s JOIN accounts a ON a.id = s.account_id
		WHERE s.account_id = ? AND a.role = 'store'
		  AND NOT EXISTS (SELECT 1 FROM suspensions su WHERE su.account_id = a.id AND su.starts_at <= ? AND (su.closed OR su.ends_at > ?))
	`, storeID, at, at).Scan(&rows).Error
	if err != nil {
		return StoreTerms{}, fmt.Errorf("store terms: %w", err)
	}
	if len(rows) == 0 {
		return StoreTerms{}, ErrStoreUnavailable
	}
	return rows[0], nil
}

func (s *PostgresStore) Sellable(ctx context.Context, storeID int64, ids []int64, _ time.Time) (map[int64]Sellable, error) {
	var rows []Sellable
	err := s.db.WithContext(ctx).Raw(`
		SELECT id, name, unit, price, available FROM products WHERE store_id = ? AND id IN ? AND NOT hidden
	`, storeID, ids).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("sellable products: %w", err)
	}
	out := make(map[int64]Sellable, len(rows))
	for _, r := range rows {
		out[r.ID] = r
	}
	return out, nil
}

func (s *PostgresStore) Create(ctx context.Context, o Order) (int64, error) {
	var id int64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// A code already taken leaves no row: try another.
		for try := 0; id == 0; try++ {
			if try == 10 {
				return fmt.Errorf("create order: no free code")
			}
			var ids []int64
			err := tx.Raw(`
				INSERT INTO orders (code, store_id, buyer_id, handover, address, note, delivery_fee, status, created_at, updated_at, answer_by)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (code) DO NOTHING
				RETURNING id
			`, newCode(), o.StoreID, o.BuyerID, string(o.Handover), o.Address, o.Note, o.DeliveryFee, string(o.Status), o.CreatedAt, o.UpdatedAt, o.AnswerBy).Scan(&ids).Error
			if err != nil {
				return fmt.Errorf("create order: %w", err)
			}
			if len(ids) > 0 {
				id = ids[0]
			}
		}
		for _, l := range o.Lines {
			err := tx.Exec(`INSERT INTO order_lines (order_id, product_id, name, unit, price, quantity) VALUES (?, ?, ?, ?, ?, ?)`,
				id, l.ProductID, l.Name, l.Unit, l.Price, l.Quantity).Error
			if err != nil {
				return fmt.Errorf("order line: %w", err)
			}
		}
		return nil
	})
	return id, err
}

// orderRow is flat: GORM leaves an embedded struct of an unexported type
// empty.
type orderRow struct {
	ID                                          int64
	Code                                        string
	StoreID                                     int64
	StoreName, StorePhone, StoreArea, StoreAddr string
	BuyerID                                     int64
	BuyerName, BuyerPhone, BuyerRole            string
	Handover, Address, Note                     string
	DeliveryFee                                 int64
	Status, CancelledBy                         string
	CreatedAt, UpdatedAt                        time.Time
	AnswerBy, ReadyAt, HandedOverAt, ReceivedAt *time.Time
}

type lineRow struct {
	OrderID int64
	Line
}

const orderQuery = `
	SELECT o.id, o.code, o.store_id, s.name AS store_name, sa.phone AS store_phone, s.area AS store_area, s.address AS store_addr,
	       o.buyer_id, b.full_name AS buyer_name, b.phone AS buyer_phone, b.role AS buyer_role,
	       o.handover, o.address, o.note, o.delivery_fee, o.status, o.cancelled_by,
	       o.created_at, o.updated_at, o.answer_by, o.ready_at, o.handed_over_at, o.received_at
	FROM orders o
	JOIN store_profiles s ON s.account_id = o.store_id
	JOIN accounts sa ON sa.id = o.store_id
	JOIN accounts b ON b.id = o.buyer_id
`

func (s *PostgresStore) orders(ctx context.Context, where string, args ...any) ([]Order, error) {
	var rows []orderRow
	if err := s.db.WithContext(ctx).Raw(orderQuery+where, args...).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("list orders: %w", err)
	}
	list := make([]Order, len(rows))
	at := map[int64]int{}
	ids := make([]int64, len(rows))
	for i, r := range rows {
		list[i] = Order{
			ID: r.ID, Code: r.Code, StoreID: r.StoreID, StoreName: r.StoreName, StorePhone: r.StorePhone, StoreArea: r.StoreArea, StoreAddr: r.StoreAddr,
			BuyerID: r.BuyerID, BuyerName: r.BuyerName, BuyerPhone: r.BuyerPhone, BuyerRole: accounts.Role(r.BuyerRole),
			Handover: Handover(r.Handover), Address: r.Address, Note: r.Note, DeliveryFee: r.DeliveryFee,
			Status: Status(r.Status), CancelledBy: Party(r.CancelledBy), Lines: []Line{},
			CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, AnswerBy: r.AnswerBy, ReadyAt: r.ReadyAt, HandedOverAt: r.HandedOverAt, ReceivedAt: r.ReceivedAt,
		}
		at[r.ID], ids[i] = i, r.ID
	}
	if len(ids) == 0 {
		return list, nil
	}
	var lines []struct {
		OrderID   int64
		ID        int64
		ProductID int64
		Name      string
		Unit      string
		Price     int64
		Quantity  int
		SoldOut   bool
		PhotoKey  string
	}
	err := s.db.WithContext(ctx).Raw(`
		SELECT l.order_id, l.id, coalesce(l.product_id, 0) AS product_id, l.name, l.unit, l.price, l.quantity, l.sold_out,
		       coalesce((SELECT ph.key FROM product_photos ph WHERE ph.product_id = l.product_id ORDER BY ph.id LIMIT 1), '') AS photo_key
		FROM order_lines l WHERE l.order_id IN ? ORDER BY l.id
	`, ids).Scan(&lines).Error
	if err != nil {
		return nil, fmt.Errorf("order lines: %w", err)
	}
	for _, l := range lines {
		i := at[l.OrderID]
		list[i].Lines = append(list[i].Lines, Line{ID: l.ID, ProductID: l.ProductID, Name: l.Name, Unit: l.Unit, Price: l.Price, Quantity: l.Quantity, SoldOut: l.SoldOut, PhotoKey: l.PhotoKey})
	}
	return list, nil
}

func (s *PostgresStore) Get(ctx context.Context, id int64) (Order, error) {
	list, err := s.orders(ctx, `WHERE o.id = ?`, id)
	if err != nil {
		return Order{}, err
	}
	if len(list) == 0 {
		return Order{}, ErrNotFound
	}
	return list[0], nil
}

func (s *PostgresStore) ForBuyer(ctx context.Context, buyerID int64) ([]Order, error) {
	return s.orders(ctx, `WHERE o.buyer_id = ? ORDER BY o.created_at DESC, o.id DESC LIMIT 50`, buyerID)
}

// ForStore: what the store must answer first, then what it must do, then
// what waits for the buyer, then the finished ones; newest first in each.
func (s *PostgresStore) ForStore(ctx context.Context, storeID int64) ([]Order, error) {
	return s.orders(ctx, `WHERE o.store_id = ?
		ORDER BY CASE o.status WHEN 'placed' THEN 0 WHEN 'accepted' THEN 1 WHEN 'ready' THEN 1 WHEN 'changed' THEN 2 WHEN 'handed_over' THEN 2 ELSE 3 END,
		         o.created_at DESC, o.id DESC
		LIMIT 100`, storeID)
}

func (s *PostgresStore) Apply(ctx context.Context, id int64, c Change) error {
	from := make([]string, len(c.From))
	for i, st := range c.From {
		from[i] = string(st)
	}
	set := map[string]any{"status": string(c.To), "updated_at": c.At, "answer_by": c.AnswerBy}
	switch c.To {
	case StatusReady:
		set["ready_at"] = c.At
	case StatusHandedOver:
		set["handed_over_at"] = c.At
	case StatusReceived:
		set["received_at"] = c.At
	}
	if c.CancelledBy != "" {
		set["cancelled_by"] = string(c.CancelledBy)
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Past its deadline a placed or changed order is over, even before
		// Expire has run (answer_by is set only on those).
		q := tx.Table("orders").Where("id = ? AND status IN ? AND (answer_by IS NULL OR answer_by > ?)", id, from, c.At)
		if c.StoreID != 0 {
			q = q.Where("store_id = ?", c.StoreID)
		}
		if c.BuyerID != 0 {
			q = q.Where("buyer_id = ?", c.BuyerID)
		}
		res := q.Updates(set)
		if res.Error != nil {
			return fmt.Errorf("change order: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrOrderChanged
		}
		if len(c.SoldOut) > 0 {
			if err := tx.Exec(`UPDATE order_lines SET sold_out = true WHERE order_id = ? AND id IN ?`, id, c.SoldOut).Error; err != nil {
				return fmt.Errorf("sold-out lines: %w", err)
			}
		}
		return nil
	})
}

func (s *PostgresStore) Expire(ctx context.Context, at time.Time) ([]int64, error) {
	var ids []int64
	err := s.db.WithContext(ctx).Raw(`
		UPDATE orders SET status = 'expired', answer_by = NULL, updated_at = ?
		WHERE status IN ('placed', 'changed') AND answer_by <= ?
		RETURNING id
	`, at, at).Scan(&ids).Error
	if err != nil {
		return nil, fmt.Errorf("expire orders: %w", err)
	}
	return ids, nil
}

func (s *PostgresStore) Receive(ctx context.Context, handedBefore, at time.Time) ([]int64, error) {
	var ids []int64
	err := s.db.WithContext(ctx).Raw(`
		UPDATE orders SET status = 'received', received_at = ?, updated_at = ?
		WHERE status = 'handed_over' AND handed_over_at <= ?
		RETURNING id
	`, at, at, handedBefore).Scan(&ids).Error
	if err != nil {
		return nil, fmt.Errorf("receive orders: %w", err)
	}
	return ids, nil
}
