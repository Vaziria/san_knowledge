package push

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/wargasipil/hai-tukang/internal/orders"
)

// OrderNotifier tells the other side about order events (orders.Notifier),
// in the background.
type OrderNotifier struct {
	Push *Service
}

func (n OrderNotifier) Notify(ctx context.Context, o orders.Order, e orders.Event) {
	recipient, compose := orderMessage(o, e)
	if recipient == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		n.Push.Notify(ctx, recipient, compose)
	}()
}

// orderMessage is who to tell about e, and what, in a language.
func orderMessage(o orders.Order, e orders.Event) (int64, func(string, *time.Location) Message) {
	tag := fmt.Sprintf("order-%d-%s", o.ID, e)
	say := func(id, en [2]string) func(string, *time.Location) Message {
		return func(language string, _ *time.Location) Message {
			m := id
			if language == "en" {
				m = en
			}
			return Message{Title: m[0], Body: m[1], URL: "/", Tag: tag}
		}
	}
	code, store, buyer, total := o.Code, o.StoreName, o.BuyerName, rupiah(o.Total())
	switch e {
	case orders.EventPlaced:
		items := strconv.Itoa(len(o.Lines))
		return o.StoreID, say(
			[2]string{"Pesanan baru " + code, buyer + " memesan " + items + " barang, " + total + ". Terima atau tolak dalam 24 jam."},
			[2]string{"New order " + code, buyer + " ordered " + items + " items, " + total + ". Accept or reject it within 24 hours."})
	case orders.EventAccepted:
		return o.BuyerID, say(
			[2]string{"Pesanan " + code + " diterima", store + " sedang menyiapkan pesanan Anda."},
			[2]string{"Order " + code + " accepted", store + " is preparing your order."})
	case orders.EventChanged:
		return o.BuyerID, say(
			[2]string{"Ada barang yang habis", store + " menandai sebagian pesanan " + code + " habis. Total baru " + total + ": setujui atau batalkan dalam 24 jam."},
			[2]string{"Some items are sold out", store + " marked part of order " + code + " sold out. New total " + total + ": agree or cancel within 24 hours."})
	case orders.EventChangeConfirmed:
		return o.StoreID, say(
			[2]string{"Pesanan " + code + " disetujui", buyer + " setuju dengan total baru. Siapkan pesanannya."},
			[2]string{"Order " + code + " agreed", buyer + " agreed to the new total. Prepare the order."})
	case orders.EventRejected:
		return o.BuyerID, say(
			[2]string{"Pesanan " + code + " ditolak", store + " tidak dapat memenuhi pesanan ini. Anda bisa memesan di toko lain."},
			[2]string{"Order " + code + " rejected", store + " cannot fill this order. You can order from another store."})
	case orders.EventCancelled:
		if o.CancelledBy == orders.PartyBuyer {
			return o.StoreID, say(
				[2]string{"Pesanan " + code + " dibatalkan", buyer + " membatalkan pesanan ini."},
				[2]string{"Order " + code + " cancelled", buyer + " cancelled this order."})
		}
		return o.BuyerID, say(
			[2]string{"Pesanan " + code + " dibatalkan", store + " membatalkan pesanan ini."},
			[2]string{"Order " + code + " cancelled", store + " cancelled this order."})
	case orders.EventReady:
		if o.Handover == orders.HandoverPickup {
			return o.BuyerID, say(
				[2]string{"Pesanan " + code + " siap diambil", "Ambil di " + store + ", " + o.StoreAddr + ", dan tunjukkan kode " + code + "."},
				[2]string{"Order " + code + " is ready", "Pick it up at " + store + ", " + o.StoreAddr + ", and show the code " + code + "."})
		}
		return o.BuyerID, say(
			[2]string{"Pesanan " + code + " sedang diantar", store + " sedang mengantar pesanan Anda."},
			[2]string{"Order " + code + " is on its way", store + " is delivering your order."})
	case orders.EventHandedOver:
		return o.BuyerID, say(
			[2]string{"Pesanan " + code + " sudah diserahkan", store + " menandai pesanan ini sudah sampai. Konfirmasi setelah Anda menerimanya."},
			[2]string{"Order " + code + " handed over", store + " marked this order as handed over. Confirm once you have it."})
	case orders.EventReceived:
		return o.StoreID, say(
			[2]string{"Pesanan " + code + " sudah diterima", buyer + " sudah menerima pesanan ini."},
			[2]string{"Order " + code + " received", buyer + " has received this order."})
	case orders.EventExpired:
		return o.BuyerID, say(
			[2]string{"Pesanan " + code + " dibatalkan otomatis", "Tidak dijawab dalam 24 jam. Anda bisa memesan lagi, di toko ini atau toko lain."},
			[2]string{"Order " + code + " cancelled automatically", "It was not answered within 24 hours. You can order again, here or at another store."})
	}
	return 0, nil
}

// rupiah writes whole rupiah as in Indonesia: Rp 15.000.
func rupiah(n int64) string {
	digits := strconv.FormatInt(n, 10)
	out := []byte{}
	for i := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			out = append(out, '.')
		}
		out = append(out, digits[i])
	}
	return "Rp " + string(out)
}
