package push

import (
	"strings"
	"testing"
	"time"

	"github.com/wargasipil/hai-tukang/internal/orders"
)

func sampleOrder(h orders.Handover, cancelledBy orders.Party) orders.Order {
	return orders.Order{
		ID: 42, Code: "K7QX3M", StoreID: 20, StoreName: "Toko Sinar", StoreAddr: "Jl. Melati 5",
		BuyerID: 10, BuyerName: "Ayu", Handover: h, DeliveryFee: 10000, CancelledBy: cancelledBy,
		Lines: []orders.Line{{Price: 15000, Quantity: 3}, {Price: 8000, Quantity: 2, SoldOut: true}},
	}
}

func TestOrderMessages(t *testing.T) {
	jakarta, _ := time.LoadLocation("Asia/Jakarta")
	delivery, pickup := sampleOrder(orders.HandoverDelivery, ""), sampleOrder(orders.HandoverPickup, "")
	for _, tc := range []struct {
		name      string
		o         orders.Order
		e         orders.Event
		language  string
		recipient int64
		title     string
		body      string
	}{
		{"placed", delivery, orders.EventPlaced, "id", 20,
			"Pesanan baru K7QX3M", "Ayu memesan 2 barang, Rp 55.000. Terima atau tolak dalam 24 jam."},
		{"placed, en", delivery, orders.EventPlaced, "en", 20,
			"New order K7QX3M", "Ayu ordered 2 items, Rp 55.000. Accept or reject it within 24 hours."},
		{"accepted", delivery, orders.EventAccepted, "id", 10,
			"Pesanan K7QX3M diterima", "Toko Sinar sedang menyiapkan pesanan Anda."},
		{"changed", delivery, orders.EventChanged, "id", 10,
			"Ada barang yang habis", "Toko Sinar menandai sebagian pesanan K7QX3M habis. Total baru Rp 55.000: setujui atau batalkan dalam 24 jam."},
		{"changed, en", delivery, orders.EventChanged, "en", 10,
			"Some items are sold out", "Toko Sinar marked part of order K7QX3M sold out. New total Rp 55.000: agree or cancel within 24 hours."},
		{"change confirmed", delivery, orders.EventChangeConfirmed, "id", 20,
			"Pesanan K7QX3M disetujui", "Ayu setuju dengan total baru. Siapkan pesanannya."},
		{"rejected", delivery, orders.EventRejected, "id", 10,
			"Pesanan K7QX3M ditolak", "Toko Sinar tidak dapat memenuhi pesanan ini. Anda bisa memesan di toko lain."},
		{"cancelled by the buyer", sampleOrder(orders.HandoverDelivery, orders.PartyBuyer), orders.EventCancelled, "id", 20,
			"Pesanan K7QX3M dibatalkan", "Ayu membatalkan pesanan ini."},
		{"cancelled by the store", sampleOrder(orders.HandoverDelivery, orders.PartyStore), orders.EventCancelled, "en", 10,
			"Order K7QX3M cancelled", "Toko Sinar cancelled this order."},
		{"ready for pickup", pickup, orders.EventReady, "id", 10,
			"Pesanan K7QX3M siap diambil", "Ambil di Toko Sinar, Jl. Melati 5, dan tunjukkan kode K7QX3M."},
		{"out for delivery", delivery, orders.EventReady, "id", 10,
			"Pesanan K7QX3M sedang diantar", "Toko Sinar sedang mengantar pesanan Anda."},
		{"out for delivery, en", delivery, orders.EventReady, "en", 10,
			"Order K7QX3M is on its way", "Toko Sinar is delivering your order."},
		{"handed over", delivery, orders.EventHandedOver, "id", 10,
			"Pesanan K7QX3M sudah diserahkan", "Toko Sinar menandai pesanan ini sudah sampai. Konfirmasi setelah Anda menerimanya."},
		{"received", delivery, orders.EventReceived, "id", 20,
			"Pesanan K7QX3M sudah diterima", "Ayu sudah menerima pesanan ini."},
		{"expired", delivery, orders.EventExpired, "id", 10,
			"Pesanan K7QX3M dibatalkan otomatis", "Tidak dijawab dalam 24 jam. Anda bisa memesan lagi, di toko ini atau toko lain."},
		{"expired, en", delivery, orders.EventExpired, "en", 10,
			"Order K7QX3M cancelled automatically", "It was not answered within 24 hours. You can order again, here or at another store."},
	} {
		recipient, compose := orderMessage(tc.o, tc.e)
		if recipient != tc.recipient {
			t.Errorf("%s: to %d, want %d", tc.name, recipient, tc.recipient)
			continue
		}
		m := compose(tc.language, jakarta)
		if m.Title != tc.title || m.Body != tc.body {
			t.Errorf("%s: %q / %q\nwant %q / %q", tc.name, m.Title, m.Body, tc.title, tc.body)
		}
		if m.URL != "/" || !strings.HasPrefix(m.Tag, "order-42") {
			t.Errorf("%s: url %q tag %q, want / and order-42…", tc.name, m.URL, m.Tag)
		}
	}
}

func TestRupiah(t *testing.T) {
	for n, want := range map[int64]string{0: "Rp 0", 999: "Rp 999", 1000: "Rp 1.000", 15000: "Rp 15.000", 1234567890: "Rp 1.234.567.890"} {
		if got := rupiah(n); got != want {
			t.Errorf("rupiah(%d) = %q, want %q", n, got, want)
		}
	}
}
