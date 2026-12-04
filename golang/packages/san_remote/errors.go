package san_remote

import (
	"errors"

	"connectrpc.com/connect"
)

// The kinds of failure a service answers with, by its Connect code (the
// hub, and the services built on the bridge, give each error its code).
// Match them with errors.Is; errors.As(err, &e) with an *Error gives the
// code and reason.
var (
	// ErrInvalid (InvalidArgument): a request the service would refuse,
	// checked before anything runs in the browser (a tab id that is not
	// there, a site's post too long).
	ErrInvalid = errors.New("san_remote: invalid request")
	// ErrRefused (FailedPrecondition): the browser or the service refuses
	// for now: several browsers attached and none picked, or a site's own
	// reason (not signed in, ...). Error.Reason says which. A normal outcome
	// on a schedule, not a crash.
	ErrRefused = errors.New("san_remote: refused")
	// ErrNotThere (NotFound): the browser, tab or thing asked for is not
	// there (no such id or browser name, a deleted post).
	ErrNotThere = errors.New("san_remote: not there")
	// ErrRateLimited (ResourceExhausted): the service, or the site behind
	// it, limits the caller: wait before the next call.
	ErrRateLimited = errors.New("san_remote: rate limited")
	// ErrUnavailable (Unavailable): serve is not running, no browser is
	// attached, or the browser went away during the call.
	ErrUnavailable = errors.New("san_remote: unavailable")
	// ErrAborted (Aborted): the page's script failed in the browser.
	ErrAborted = errors.New("san_remote: aborted in the browser")
	// ErrTimeout (DeadlineExceeded): the browser or the call's timeout ran
	// out.
	ErrTimeout = errors.New("san_remote: timed out")
	// ErrUnimplemented (Unimplemented): the server does not have that
	// service or method (an older one, or an extension that does not
	// announce that worker service).
	ErrUnimplemented = errors.New("san_remote: not implemented by this server")
)

// Error is what every wrapped call returns on failure: the Connect error,
// its code and the service's reason, matching the kind sentinels above
// through errors.Is and the *connect.Error through errors.As (so
// connect.CodeOf still works).
type Error struct {
	// Code is the Connect code the service answered with.
	Code connect.Code
	// Reason is the service's message, such as "several browsers are
	// attached, pick one by id or name: ...".
	Reason string
	// Kind is ErrRefused, ErrNotThere, ... (nil for a code with none).
	Kind error
	// Detail is a finer kind or nil, set by the client's WithErrorDetail
	// (San Remote Apps' ErrNotSignedIn, ErrCooldown, ...).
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

// wrap turns a generated client's error into an *Error, with the finer
// kind c's WithErrorDetail functions give it.
func (c *Client) wrap(err error) error {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return err
	}
	e := &Error{Code: ce.Code(), Reason: ce.Message(), Kind: kinds[ce.Code()], Connect: ce}
	for _, fn := range c.details {
		fn(e)
	}
	return e
}
