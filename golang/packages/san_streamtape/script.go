package san_streamtape

import (
	"cmp"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Eval works out a JavaScript string expression of the kind Streamtape's
// page builds its get_video link with:
//
//	'//str'+ ('xcdeamtape.com/get_video?id=...').substring(2).substring(1)
//	"/streamtape.com/" + ''+ ('xcdbget_video?id=...').substring(1).substring(2)
//
// It knows string literals in single or double quotes (with backslash
// escapes), + between them, parentheses, and the string methods
// .substring(a[, b]), .slice(a[, b]) and .substr(a[, n]) with whole-number
// arguments, as JavaScript does them (on the string's characters). A
// trailing ; is allowed; anything else is an error.
func Eval(expr string) (string, error) {
	p := &parser{s: expr}
	v, err := p.expr()
	if err != nil {
		return "", err
	}
	p.space()
	if p.i < len(p.s) && p.s[p.i] == ';' {
		p.i++
		p.space()
	}
	if p.i < len(p.s) {
		return "", fmt.Errorf("san_streamtape: unexpected %q at %d of the expression", clip(p.s[p.i:], 20), p.i)
	}
	return v, nil
}

// parser reads an expression from s, at i.
type parser struct {
	s string
	i int
}

func (p *parser) space() {
	for p.i < len(p.s) && strings.ContainsRune(" \t\r\n", rune(p.s[p.i])) {
		p.i++
	}
}

func (p *parser) fail(what string) error {
	if p.i >= len(p.s) {
		return fmt.Errorf("san_streamtape: the expression ends where %s was expected", what)
	}
	return fmt.Errorf("san_streamtape: %s expected at %d of the expression, not %q", what, p.i, clip(p.s[p.i:], 20))
}

// expr is term ('+' term)*.
func (p *parser) expr() (string, error) {
	v, err := p.term()
	if err != nil {
		return "", err
	}
	for {
		p.space()
		if p.i >= len(p.s) || p.s[p.i] != '+' {
			return v, nil
		}
		p.i++
		w, err := p.term()
		if err != nil {
			return "", err
		}
		v += w
	}
}

// term is a primary and the string methods called on it.
func (p *parser) term() (string, error) {
	p.space()
	if p.i >= len(p.s) {
		return "", p.fail("a string")
	}
	var v string
	switch c := p.s[p.i]; {
	case c == '\'' || c == '"':
		s, err := p.literal()
		if err != nil {
			return "", err
		}
		v = s
	case c == '(':
		p.i++
		s, err := p.expr()
		if err != nil {
			return "", err
		}
		p.space()
		if p.i >= len(p.s) || p.s[p.i] != ')' {
			return "", p.fail(")")
		}
		p.i++
		v = s
	default:
		return "", p.fail("a string")
	}
	for {
		p.space()
		if p.i >= len(p.s) || p.s[p.i] != '.' {
			return v, nil
		}
		p.i++
		p.space()
		start := p.i
		for p.i < len(p.s) && (p.s[p.i] >= 'a' && p.s[p.i] <= 'z' || p.s[p.i] >= 'A' && p.s[p.i] <= 'Z') {
			p.i++
		}
		name := p.s[start:p.i]
		args, err := p.args()
		if err != nil {
			return "", err
		}
		if v, err = call(v, name, args); err != nil {
			return "", err
		}
	}
}

// literal reads a quoted string with JavaScript's backslash escapes.
func (p *parser) literal() (string, error) {
	q := p.s[p.i]
	p.i++
	var b strings.Builder
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch {
		case c == q:
			p.i++
			return b.String(), nil
		case c == '\n':
			return "", p.fail("the string's end")
		case c == '\\' && p.i+1 < len(p.s):
			p.i++
			e := p.s[p.i]
			switch e {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case 'x', 'u':
				n := 2
				if e == 'u' {
					n = 4
				}
				if p.i+n >= len(p.s) {
					return "", p.fail("an escape")
				}
				r, err := strconv.ParseUint(p.s[p.i+1:p.i+1+n], 16, 32)
				if err != nil {
					return "", p.fail("an escape")
				}
				b.WriteRune(rune(r))
				p.i += n
			default:
				b.WriteByte(e)
			}
			p.i++
		default:
			b.WriteByte(c)
			p.i++
		}
	}
	return "", p.fail("the string's end")
}

// args reads "(" [int ("," int)*] ")".
func (p *parser) args() ([]int, error) {
	p.space()
	if p.i >= len(p.s) || p.s[p.i] != '(' {
		return nil, p.fail("(")
	}
	p.i++
	var out []int
	for {
		p.space()
		if p.i < len(p.s) && p.s[p.i] == ')' && len(out) == 0 {
			p.i++
			return out, nil
		}
		start := p.i
		if p.i < len(p.s) && (p.s[p.i] == '-' || p.s[p.i] == '+') {
			p.i++
		}
		for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
			p.i++
		}
		n, err := strconv.Atoi(p.s[start:p.i])
		if err != nil {
			p.i = start
			return nil, p.fail("a whole number")
		}
		out = append(out, n)
		p.space()
		if p.i < len(p.s) && p.s[p.i] == ',' {
			p.i++
			continue
		}
		if p.i < len(p.s) && p.s[p.i] == ')' {
			p.i++
			return out, nil
		}
		return nil, p.fail(", or )")
	}
}

// call does s.<name>(args...) as JavaScript does, on s's characters.
func call(s, name string, args []int) (string, error) {
	r := []rune(s)
	n := len(r)
	clamp := func(i int) int { return min(max(i, 0), n) }
	rel := func(i int) int { // slice's and substr's: negative from the end
		if i < 0 {
			i += n
		}
		return clamp(i)
	}
	arg := func(i, def int) int {
		if i < len(args) {
			return args[i]
		}
		return def
	}
	if len(args) > 2 {
		return "", fmt.Errorf("san_streamtape: .%s with %d arguments", name, len(args))
	}
	switch name {
	case "substring":
		a, b := clamp(arg(0, 0)), clamp(arg(1, n))
		if a > b {
			a, b = b, a
		}
		return string(r[a:b]), nil
	case "slice":
		a, b := rel(arg(0, 0)), rel(arg(1, n))
		if a >= b {
			return "", nil
		}
		return string(r[a:b]), nil
	case "substr":
		a := rel(arg(0, 0))
		b := clamp(a + max(arg(1, n), 0))
		return string(r[a:b]), nil
	case "toString", "trim":
		if len(args) > 0 {
			return "", fmt.Errorf("san_streamtape: .%s with arguments", name)
		}
		if name == "trim" {
			return strings.TrimSpace(s), nil
		}
		return s, nil
	}
	return "", fmt.Errorf("san_streamtape: unknown string method .%s", name)
}

// assignRe finds `document.getElementById('<id>').innerHTML =` (any quotes
// and spaces); the expression assigned starts where it ends.
var assignRe = regexp.MustCompile(`getElementById\(\s*(?:'([\w-]+)'|"([\w-]+)")\s*\)\s*\.\s*innerHTML\s*=\s*`)

// assignment is one `getElementById(id).innerHTML = <value>` of a page
// whose value Eval worked out.
type assignment struct{ id, value string }

// assignments are the page's innerHTML assignments whose value is an
// expression Eval knows, in the page's order.
func assignments(page string) []assignment {
	var out []assignment
	for _, m := range assignRe.FindAllStringSubmatchIndex(page, -1) {
		var id string
		if m[2] >= 0 {
			id = page[m[2]:m[3]]
		} else {
			id = page[m[4]:m[5]]
		}
		p := &parser{s: page, i: m[1]}
		v, err := p.expr()
		if err != nil {
			continue
		}
		out = append(out, assignment{id, v})
	}
	return out
}

// linkIDs are the elements whose assignment GetVideoLink takes, in order:
// the /e/ page sets robotlink, botlink and ideoolink, the /v/ page
// norobotlink, captchalink and ideoooolink.
var linkIDs = []string{"robotlink", "norobotlink", "botlink", "ideoolink"}

// GetVideoLink finds the video's get_video link in a Streamtape player
// page (/e/<code>/ or /v/<code>/...): the value the page's scripts assign
// to robotlink's innerHTML, the last such assignment (else norobotlink's,
// botlink's, ideoolink's, then any other element's whose value is a
// get_video link), worked out with Eval, made absolute with https: and
// "&stream=1" added, as the player does. A value that is no whole
// get_video link with an id and a token is passed over: the /e/ page's
// ideoolink scripts build broken ones ("/streamtape.com/bget_video?..."). The same link written in the
// page's hidden <div>s carries a decoy token (get_video answers it with no
// video) and is never read.
func GetVideoLink(page string) (string, error) {
	as := assignments(page)
	var bad error
	pick := func(ok func(assignment) bool) string {
		for i := len(as) - 1; i >= 0; i-- {
			if !ok(as[i]) || !strings.Contains(as[i].value, "get_video") {
				continue
			}
			link, err := absGetVideo(as[i].value)
			if err == nil {
				return link
			}
			bad = cmp.Or(bad, err)
		}
		return ""
	}
	for _, id := range linkIDs {
		if link := pick(func(a assignment) bool { return a.id == id }); link != "" {
			return link, nil
		}
	}
	if link := pick(func(assignment) bool { return true }); link != "" {
		return link, nil
	}
	if bad != nil {
		return "", bad
	}
	return "", &kindError{msg: "no script builds the get_video link", kind: ErrNoVideo}
}

// absGetVideo makes a script's get_video value ("//streamtape.com/get_video?...",
// also with one slash or none) an https link with stream=1.
func absGetVideo(v string) (string, error) {
	v = strings.TrimSpace(v)
	if !strings.HasPrefix(strings.ToLower(v), "http") {
		v = "https://" + strings.TrimLeft(v, "/")
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || !strings.Contains(u.Host, ".") || u.Path != "/get_video" {
		return "", &kindError{msg: fmt.Sprintf("the get_video link the script builds, %q, is no link", clip(v, 120)), kind: ErrNoVideo}
	}
	u.Scheme = "https"
	q := u.Query()
	if q.Get("id") == "" || q.Get("token") == "" {
		return "", &kindError{msg: fmt.Sprintf("the get_video link the script builds, %q, has no id or token", clip(v, 120)), kind: ErrNoVideo}
	}
	if !q.Has("stream") {
		u.RawQuery += "&stream=1"
	}
	return u.String(), nil
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "..."
	}
	return s
}
