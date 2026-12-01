package san_vidhide

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// packedRe finds Dean Edwards' packer in a page:
// eval(function(p,a,c,k,e,d){...}('<p>',<a>,<c>,'<k>'.split('|'),0,{})).
var packedRe = regexp.MustCompile(`(?s)eval\(function\(p,a,c,k,e,[dr]\)\{.*?\}\(\s*'((?:[^'\\]|\\.)*)'\s*,\s*(\d+)\s*,\s*(\d+)\s*,\s*'((?:[^'\\]|\\.)*)'\.split\('\|'\)`)

// wordRe is a packed script's token, as the packer's \b\w+\b (ASCII).
var wordRe = regexp.MustCompile(`\b\w+\b`)

// digits62 are the packer's digits: 0-9, a-z, then A-Z (radix up to 62).
const digits62 = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

// HasPacked says whether page holds a packed script.
func HasPacked(page []byte) bool { return packedRe.Match(page) }

// Unpack finds the first packed script in page (Dean Edwards' packer,
// which VidHide's player page uses, in its short form
// function(p,a,c,k,e,d){while(c--)if(k[c])p=p.replace(...)}; a copy of
// san_filemoon's) and gives it back unpacked: each word of the packed code
// is a number in base radix (up to 62: 0-9, a-z, A-Z) naming its keyword,
// and a word whose keyword is empty stays as it is.
func Unpack(page []byte) (string, error) {
	m := packedRe.FindSubmatch(page)
	if m == nil {
		return "", fmt.Errorf("san_vidhide: no packed script (eval(function(p,a,c,k,e,d)...)")
	}
	radix, err1 := strconv.Atoi(string(m[2]))
	count, err2 := strconv.Atoi(string(m[3]))
	if err1 != nil || err2 != nil || radix < 2 || radix > 62 || count > 1<<20 {
		return "", fmt.Errorf("san_vidhide: the packed script's radix %s or count %s is out of range", m[2], m[3])
	}
	code := jsUnquote(string(m[1]))
	keys := strings.Split(jsUnquote(string(m[4])), "|")
	words := make(map[string]string, count)
	for i := range count {
		if i < len(keys) && keys[i] != "" {
			words[baseN(i, radix)] = keys[i]
		}
	}
	return wordRe.ReplaceAllStringFunc(code, func(w string) string {
		if k, ok := words[w]; ok {
			return k
		}
		return w
	}), nil
}

// baseN writes n in base radix with the packer's digits.
func baseN(n, radix int) string {
	if n < radix {
		return digits62[n : n+1]
	}
	return baseN(n/radix, radix) + digits62[n%radix:n%radix+1]
}

// Player is what a player script (unpacked, or the page's own) names; ""
// is not given.
type Player struct {
	// Links are its var links={...}: the stream sources by name ("hls4",
	// "hls3", "hls2"), as written (hls4 is a path on the page's host).
	Links map[string]string
	// File is the first source's link when the JW Player setup names it as
	// a string (sources:[{file:"..."}]) rather than through links.
	File string
	// Image is the poster (image:"..."); Duration the length as the page
	// gives it (duration:"2208.78"), in seconds.
	Image, Duration string
}

var (
	linksRe    = regexp.MustCompile(`(?s)\blinks\s*=\s*(\{[^{}]*\})`)
	linkPairRe = regexp.MustCompile(`["']?(\w+)["']?\s*:\s*(?:"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)')`)
	sourcesRe  = regexp.MustCompile(`(?s)sources\s*:\s*\[\s*\{[^}]*?\bfile\s*:\s*(?:"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)')`)
	imageRe    = regexp.MustCompile(`[{,]\s*["']?image["']?\s*:\s*(?:"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)')`)
	durationRe = regexp.MustCompile(`[{,]\s*["']?duration["']?\s*:\s*["']?([0-9]+(?:\.[0-9]+)?)`)
)

// PlayerScript reads a player script: its links object and its JW Player
// setup's source, poster and length.
func PlayerScript(script string) Player {
	var p Player
	if m := linksRe.FindStringSubmatch(script); m != nil {
		if json.Unmarshal([]byte(m[1]), &p.Links) != nil {
			// Not JSON (single quotes, bare names): read the pairs.
			p.Links = map[string]string{}
			for _, kv := range linkPairRe.FindAllStringSubmatch(m[1], -1) {
				p.Links[kv[1]] = jsUnquote(kv[2] + kv[3])
			}
		}
		for k, v := range p.Links {
			if v = strings.TrimSpace(v); v == "" {
				delete(p.Links, k)
			} else {
				p.Links[k] = v
			}
		}
	}
	if m := sourcesRe.FindStringSubmatch(script); m != nil {
		p.File = strings.TrimSpace(jsUnquote(m[1] + m[2]))
	}
	if m := imageRe.FindStringSubmatch(script); m != nil {
		p.Image = strings.TrimSpace(jsUnquote(m[1] + m[2]))
	}
	if m := durationRe.FindStringSubmatch(script); m != nil {
		p.Duration = m[1]
	}
	return p
}

// jsUnquote decodes a JavaScript string literal's escapes (\\, \', \",
// \n, \r, \t, \xHH, \uHHHH; another escaped character is itself).
func jsUnquote(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch c := s[i]; c {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'x', 'u':
			n := 2
			if c == 'u' {
				n = 4
			}
			if i+n < len(s) {
				if v, err := strconv.ParseUint(s[i+1:i+1+n], 16, 32); err == nil {
					b.WriteRune(rune(v))
					i += n
					continue
				}
			}
			b.WriteByte(c)
		default:
			_, size := utf8.DecodeRuneInString(s[i:])
			b.WriteString(s[i : i+size])
			i += size - 1
		}
	}
	return b.String()
}
