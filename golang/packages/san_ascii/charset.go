package san_ascii

import (
	"sort"

	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
)

// Charsets are the built-in character ramps. Their order does not matter:
// NewRenderer sorts every ramp by how much ink each glyph leaves in the
// chosen font, so the darkest cell always gets the emptiest glyph.
var Charsets = map[string]string{
	"standard": " .:-=+*#%@",
	"dense":    " .'`^\",:;Il!i><~+_-?][}{1)(|\\/tfjrxnuvczXYUJCLQ0OZmwqpdbkhao*#MW&8%B@$",
	"blocks":   " ░▒▓█",
	"dots":     " ·•●",
	"binary":   " 01",
}

// Fonts are the embedded monospace fonts (the Go fonts, BSD licensed),
// so the tool needs no font installed on the machine.
var Fonts = map[string][]byte{
	"gomono":     gomono.TTF,
	"gomonobold": gomonobold.TTF,
}

// CharsetNames returns the built-in ramp names, sorted.
func CharsetNames() []string { return keys(Charsets) }

// FontNames returns the embedded font names, sorted.
func FontNames() []string { return keys(Fonts) }

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// uniqueRunes returns the runes of s in order, without repeats.
func uniqueRunes(s string) []rune {
	seen := map[rune]bool{}
	var out []rune
	for _, r := range s {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}
