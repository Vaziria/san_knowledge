package san_moviemov

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// Error is the site refusing a call: its status, its message, and for a
// 422 the fields it named, in its order.
type Error struct {
	Status  int
	Message string
	Fields  []FieldError
}

// FieldError is a field the site refused, with its messages.
type FieldError struct {
	Field    string
	Messages []string
}

// Error says each field and its messages when the site named fields
// ("MovieMov: embed_url: The embed url field must be a valid URL. (422)"),
// else the message.
func (e *Error) Error() string {
	if len(e.Fields) == 0 {
		return fmt.Sprintf("MovieMov: %s (%d)", e.Message, e.Status)
	}
	parts := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		parts[i] = f.Field + ": " + strings.Join(f.Messages, " ")
	}
	return fmt.Sprintf("MovieMov: %s (%d)", strings.Join(parts, "; "), e.Status)
}

// IsStatus says whether err is the site answering status.
func IsStatus(err error, status int) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == status
}

// siteError reads an error answer: Laravel's {"message": ..., "errors":
// {"field": ["..."]}}, the fields in the order the site gave them.
func siteError(res *http.Response, data []byte) *Error {
	e := &Error{Status: res.StatusCode}
	var body struct {
		Message string          `json:"message"`
		Errors  json.RawMessage `json:"errors"`
	}
	if json.Unmarshal(data, &body) != nil {
		e.Message = res.Status + ", not JSON (" + snippet(data) + ")"
		return e
	}
	e.Message = body.Message
	if e.Message == "" {
		e.Message = res.Status
	}
	e.Fields = fieldErrors(body.Errors)
	return e
}

// fieldErrors reads a 422's errors object in its order.
func fieldErrors(raw json.RawMessage) []FieldError {
	if len(raw) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var out []FieldError
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return out
		}
		name, _ := t.(string)
		var msgs []string
		var one string
		var v json.RawMessage
		if dec.Decode(&v) != nil {
			return out
		}
		if json.Unmarshal(v, &msgs) != nil && json.Unmarshal(v, &one) == nil {
			msgs = []string{one}
		}
		out = append(out, FieldError{Field: name, Messages: msgs})
	}
	return out
}
