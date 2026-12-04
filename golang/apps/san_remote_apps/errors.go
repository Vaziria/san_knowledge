package san_remote_apps

import (
	"errors"
	"strings"

	"connectrpc.com/connect"

	"github.com/wargasipil/san_remote"
)

// The kinds of failure, by Connect code: the bridge's (san_remote.ErrInvalid
// and the others), here so one import is enough. A site's request it would
// refuse is ErrInvalid, checked before anything is pressed; a site's
// refusal for now (not signed in, another language, Shopee's cooldown or
// full slots) is ErrRefused, with Error.Reason saying which.
var (
	ErrInvalid       = san_remote.ErrInvalid
	ErrRefused       = san_remote.ErrRefused
	ErrNotThere      = san_remote.ErrNotThere
	ErrRateLimited   = san_remote.ErrRateLimited
	ErrUnavailable   = san_remote.ErrUnavailable
	ErrAborted       = san_remote.ErrAborted
	ErrTimeout       = san_remote.ErrTimeout
	ErrUnimplemented = san_remote.ErrUnimplemented
)

// Finer kinds of ErrRefused, told apart by the site service's own words
// (the site packages' sentinel errors, which the reason starts with or
// holds). Each also matches ErrRefused.
var (
	// ErrNotSignedIn: the browser is not signed in to the site.
	ErrNotSignedIn = errors.New("san_remote: not signed in")
	// ErrCooldown: Shopee's Naikkan Produk bumped the product less than 4
	// hours ago.
	ErrCooldown = errors.New("san_remote: cooldown")
	// ErrSlotsFull: all of Shopee's Naikkan Produk slots are in use.
	ErrSlotsFull = errors.New("san_remote: slots full")
	// ErrNotLive: the Shopee product is not live.
	ErrNotLive = errors.New("san_remote: not live")
)

// The texts the finer kinds are found by; client_test checks them against
// the site packages' errors, so a reworded sentinel fails a test here.
const (
	notSignedInText = "the browser is not signed in to"
	cooldownText    = "the product was bumped less than 4 hours ago"
	slotsFullText   = "all Naikkan Produk slots are in use"
	notLiveText     = "the product is not live"
)

// siteDetail gives a site's refusal its finer kind: the client's
// san_remote.WithErrorDetail.
func siteDetail(e *san_remote.Error) {
	if e.Code != connect.CodeFailedPrecondition {
		return
	}
	switch msg := e.Reason; {
	case strings.Contains(msg, cooldownText):
		e.Detail = ErrCooldown
	case strings.Contains(msg, slotsFullText):
		e.Detail = ErrSlotsFull
	case strings.Contains(msg, notLiveText):
		e.Detail = ErrNotLive
	case strings.Contains(msg, notSignedInText):
		e.Detail = ErrNotSignedIn
	}
}
