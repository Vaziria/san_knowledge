package san_lulustream

import (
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
// which LuluStream's player page uses; a copy of san_mixdrop's) and gives
// it back unpacked: each word of the packed code is a number in base radix
// (up to 62: 0-9, a-z, A-Z) naming its keyword, and a word whose keyword
// is empty stays as it is.
func Unpack(page []byte) (string, error) {
	m := packedRe.FindSubmatch(page)
	if m == nil {
		return "", fmt.Errorf("san_lulustream: no packed script (eval(function(p,a,c,k,e,d)...)")
	}
	radix, err1 := strconv.Atoi(string(m[2]))
	count, err2 := strconv.Atoi(string(m[3]))
	if err1 != nil || err2 != nil || radix < 2 || radix > 62 || count > 1<<20 {
		return "", fmt.Errorf("san_lulustream: the packed script's radix %s or count %s is out of range", m[2], m[3])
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

// Setup is what an unpacked player script's jwplayer(...).setup({...})
// names; "" is not given.
type Setup struct {
	// File is the first source's link (sources:[{file:"..."}]), the HLS
	// master playlist; Image the poster (image:"..."); Duration the
	// length as the page gives it (duration:"101.10"), in seconds.
	File, Image, Duration string
	// Tracks are the tracks' links (tracks:[{file:"...",kind:"captions"}]),
	// without LuluStream's placeholder /srt/empty.srt and thumbnails.
	Tracks []string
}

var (
	sourcesRe  = regexp.MustCompile(`(?s)sources\s*:\s*\[\s*\{[^}]*?\bfile\s*:\s*(?:"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)')`)
	imageRe    = regexp.MustCompile(`[{,]\s*["']?image["']?\s*:\s*(?:"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)')`)
	durationRe = regexp.MustCompile(`[{,]\s*["']?duration["']?\s*:\s*["']?([0-9]+(?:\.[0-9]+)?)`)
	tracksRe   = regexp.MustCompile(`(?s)tracks\s*:\s*\[(.*?)\]`)
	trackRe    = regexp.MustCompile(`(?s)\{([^}]*)\}`)
	trackFile  = regexp.MustCompile(`\bfile\s*:\s*(?:"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)')`)
	trackKind  = regexp.MustCompile(`\bkind\s*:\s*["']([^"']*)["']`)
)

// PlayerSetup reads the JW Player setup of a script (unpacked, or the
// page's own when it is not packed).
func PlayerSetup(script string) Setup {
	var s Setup
	if m := sourcesRe.FindStringSubmatch(script); m != nil {
		s.File = strings.TrimSpace(jsUnquote(m[1] + m[2]))
	}
	if m := imageRe.FindStringSubmatch(script); m != nil {
		s.Image = strings.TrimSpace(jsUnquote(m[1] + m[2]))
	}
	if m := durationRe.FindStringSubmatch(script); m != nil {
		s.Duration = m[1]
	}
	if m := tracksRe.FindStringSubmatch(script); m != nil {
		for _, t := range trackRe.FindAllStringSubmatch(m[1], -1) {
			f := trackFile.FindStringSubmatch(t[1])
			if f == nil {
				continue
			}
			file := strings.TrimSpace(jsUnquote(f[1] + f[2]))
			kind := ""
			if k := trackKind.FindStringSubmatch(t[1]); k != nil {
				kind = strings.ToLower(k[1])
			}
			if file == "" || strings.HasSuffix(strings.ToLower(file), "/empty.srt") || kind == "thumbnails" {
				continue
			}
			s.Tracks = append(s.Tracks, file)
		}
	}
	return s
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
