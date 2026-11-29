package san_remote

import (
	"errors"
	"strings"

	"connectrpc.com/connect"
)

// The kinds of failure a san_remote service answers with, by its Connect
// code (api.fail and the hub give each error its code). Match them with
// errors.Is; errors.As(err, &e) with an *Error gives the code and reason.
var (
	// ErrInvalid (InvalidArgument): a request the site would refuse, checked
	// before anything is pressed (a post too long, a time not on the grid).
	ErrInvalid = errors.New("san_remote: invalid request")
	// ErrRefused (FailedPrecondition): the browser or the site refuses for
	// now: not signed in, the page in another language, Shopee's cooldown or
	// full slots, several browsers attached and none picked. Error.Reason
	// says which. A normal outcome on a schedule, not a crash.
	ErrRefused = errors.New("san_remote: refused")
	// ErrNotThere (NotFound): the post, chat, product or browser asked for is
	// not there (deleted, suspended, no such id or browser name).
	ErrNotThere = errors.New("san_remote: not there")
	// ErrRateLimited (ResourceExhausted): the site limits the browser (Google
	// Trends): wait before the next call.
	ErrRateLimited = errors.New("san_remote: rate limited")
	// ErrUnavailable (Unavailable): the api's serve is not running, no
	// browser is attached, or the browser went away during the call.
	ErrUnavailable = errors.New("san_remote: unavailable")
	// ErrAborted (Aborted): the page's script failed in the browser.
	ErrAborted = errors.New("san_remote: aborted in the browser")
	// ErrTimeout (DeadlineExceeded): the browser or the call's timeout ran
	// out.
	ErrTimeout = errors.New("san_remote: timed out")
	// ErrUnimplemented (Unimplemented): the api does not have that service
	// or method (an older san_remote).
	ErrUnimplemented = errors.New("san_remote: not implemented by this api")
)

// Finer kinds of ErrRefused, told apart by the service's own words (the
// site packages' sentinel errors, which the reason starts with or holds).
// Each also matches ErrRefused.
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

// Error is what every wrapped call returns on failure: the Connect error,
// its code and the service's reason, matching the kind sentinels above
// through errors.Is and the *connect.Error through errors.As (so
// connect.CodeOf still works).
type Error struct {
	// Code is the Connect code the service answered with.
	Code connect.Code
	// Reason is the service's message, such as "shopee: the product was
	// bumped less than 4 hours ago: it can be bumped again at ...".
	Reason string
	// Kind is ErrRefused, ErrNotThere, ... (nil for a code with none).
	Kind error
	// Detail is a finer kind (ErrCooldown, ErrNotSignedIn, ...) or nil.
	Detail error
	// Connect is the error the generated client returned.
	Connect *connect.Error
}

func (e *Error) Error() string { return e.Connect.Error() }

// Unwrap gives the kinds and the Connect error, for errors.Is and errors.As.
func (e *Error) Unwrap() []error {
	out := make([]error, 0, 3)
	for _, k := range []error{e.Kind, e.Detail} {
		if k != nil {
			out = append(out, k)
		}
	}
	return append(out, e.Connect)
}

// Reason is the service's message of a call's error ("" when err is nil or
// not one of the client's).
func Reason(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Reason
	}
	return ""
}

var kinds = map[connect.Code]error{
	connect.CodeInvalidArgument:    ErrInvalid,
	connect.CodeFailedPrecondition: ErrRefused,
	connect.CodeNotFound:           ErrNotThere,
	connect.CodeResourceExhausted:  ErrRateLimited,
	connect.CodeUnavailable:        ErrUnavailable,
	connect.CodeAborted:            ErrAborted,
	connect.CodeDeadlineExceeded:   ErrTimeout,
	connect.CodeUnimplemented:      ErrUnimplemented,
}

// wrap turns a generated client's error into an *Error.
func wrap(err error) error {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return err
	}
	e := &Error{Code: ce.Code(), Reason: ce.Message(), Kind: kinds[ce.Code()], Connect: ce}
	if e.Code == connect.CodeFailedPrecondition {
		switch msg := ce.Message(); {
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
	return e
}
