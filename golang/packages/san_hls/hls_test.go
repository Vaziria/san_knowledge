package hls

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// media is a media playlist of segments as long as secs, ended unless open.
func media(secs []float64, open bool) []string {
	l := []string{"#EXTM3U", "#EXT-X-VERSION:6", "#EXT-X-TARGETDURATION:8", "#EXT-X-MEDIA-SEQUENCE:0", "#EXT-X-PLAYLIST-TYPE:VOD"}
	for i, s := range secs {
		l = append(l, fmt.Sprintf("#EXTINF:%f,", s), fmt.Sprintf("seg_%03d.woff", i))
	}
	if !open {
		l = append(l, "#EXT-X-ENDLIST")
	}
	return l
}

// The tower's sample (2026-11-08): 46 segments, 224.84 seconds in all.
var sampleSegments = append([]float64{7.24, 4.92, 3.0, 3.84, 2.84, 3.0}, slices.Repeat([]float64{5.0}, 40)...)

func ms(f float64) string { return strconv.FormatFloat(float64(int64(f*1000+0.5))/1000, 'f', -1, 64) }

// SortBest: the most pixels, then the most bits a second; with KeepQuery a
// relative link, or one on the master's host without a query, gets the
// master's query (the token), one on another host or with its own query
// keeps its own. I-frame streams are not streams.
func TestMasterBestKeepQuery(t *testing.T) {
	base := "https://s8.example/hls/abc/master.m3u8?token=t1"
	text := strings.Join([]string{"#EXTM3U",
		`#EXT-X-STREAM-INF:BANDWIDTH=900000,RESOLUTION=854x352,CODECS="avc1.64001e,mp4a.40.2"`, "index_854x352.m3u8",
		`#EXT-X-STREAM-INF:BANDWIDTH=5000000,RESOLUTION=1280x528`, "https://s8.example/hls/abc/hi_bitrate_720.m3u8",
		`#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=100000,URI="iframes.m3u8"`,
		`#EXT-X-STREAM-INF:BANDWIDTH=3000000,AVERAGE-BANDWIDTH=2800000,CODECS="avc1.640028,mp4a.40.2",RESOLUTION=1920x792,FRAME-RATE=23.976`, "\r",
		"/hls/abc/index_1920x792.m3u8",
		`#EXT-X-STREAM-INF:BANDWIDTH=1500000,RESOLUTION=1280x528`, "https://cdn2.example/x/720.m3u8",
		`#EXT-X-STREAM-INF:BANDWIDTH=200000,RESOLUTION=426x176`, "low.m3u8?sig=own",
	}, "\r\n")
	streams := ParseMaster(base, text, KeepQuery())
	SortBest(streams)
	var got []string
	for _, s := range streams {
		got = append(got, fmt.Sprintf("%dx%d %d %d %v %q %s", s.Width, s.Height, s.Bandwidth, s.AverageBandwidth, s.FrameRate, s.Codecs, s.URI))
	}
	want := []string{
		`1920x792 3000000 2800000 23.976 "avc1.640028,mp4a.40.2" https://s8.example/hls/abc/index_1920x792.m3u8?token=t1`,
		`1280x528 5000000 0 0 "" https://s8.example/hls/abc/hi_bitrate_720.m3u8?token=t1`,
		`1280x528 1500000 0 0 "" https://cdn2.example/x/720.m3u8`,
		`854x352 900000 0 0 "avc1.64001e,mp4a.40.2" https://s8.example/hls/abc/index_854x352.m3u8?token=t1`,
		`426x176 200000 0 0 "" https://s8.example/hls/abc/low.m3u8?sig=own`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("streams:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if s := ParseMaster(base, strings.Join(media([]float64{4}, false), "\n"), KeepQuery()); len(s) != 0 {
		t.Errorf("a media playlist has streams: %v", s)
	}
}

// Without KeepQuery a link is resolved as RFC 3986 says (the master's query
// dropped), in the playlist's order; SortByBandwidth puts the most bits a
// second first, whatever the size.
func TestMasterPlainByBandwidth(t *testing.T) {
	const base = "https://sfaqn01.virelios.live/hls2/KZ4JLnq7XNR2f/master.m3u8?t=1"
	text := "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360\nlow.m3u8\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=5000000,RESOLUTION=1280x720\n/abs/high.m3u8\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=3000000,RESOLUTION=1920x1080\nbig.m3u8\n"
	s := ParseMaster(base, text)
	if len(s) != 3 || s[0].URI != "https://sfaqn01.virelios.live/hls2/KZ4JLnq7XNR2f/low.m3u8" || s[1].URI != "https://sfaqn01.virelios.live/abs/high.m3u8" {
		t.Fatalf("playlist order: %+v", s)
	}
	SortByBandwidth(s)
	if s[0].Resolution != "1280x720" || s[1].Resolution != "1920x1080" || s[2].String() != "640x360, 0.8 Mbps" {
		t.Errorf("by bandwidth: %+v", s)
	}
	SortBest(s)
	if s[0].Resolution != "1920x1080" {
		t.Errorf("best: %+v", s)
	}
}

// A line that is no link, or a master link that is none, keeps the line
// as written, marked Unresolved.
func TestMasterUnresolved(t *testing.T) {
	text := "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nbad%zz.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=2\nok.m3u8\n"
	s := ParseMaster("https://a.example/m.m3u8", text, KeepQuery())
	if len(s) != 2 || !s[0].Unresolved || s[0].URI != "bad%zz.m3u8" || s[1].Unresolved || s[1].URI != "https://a.example/ok.m3u8" {
		t.Errorf("%+v", s)
	}
	s = ParseMaster("%zz://", text)
	if len(s) != 2 || !s[1].Unresolved || s[1].URI != "ok.m3u8" {
		t.Errorf("no base: %+v", s)
	}
}

func TestStreamString(t *testing.T) {
	for s, want := range map[Stream]string{
		{Resolution: "1280x720", Bandwidth: 3000000}: "1280x720, 3.0 Mbps",
		{Resolution: "1280x720"}:                     "1280x720",
		{Bandwidth: 1500000}:                         "1.5 Mbps",
		{}:                                           "",
	} {
		if got := s.String(); got != want {
			t.Errorf("%+v: %q, want %q", s, got, want)
		}
	}
}

// Duration sums #EXTINF (bad or empty lengths left out), Ended is
// #EXT-X-ENDLIST; segments and the init segment are resolved; the first
// key that is not NONE is the encryption.
func TestMedia(t *testing.T) {
	for _, c := range []struct {
		lines []string
		sec   string
		ended bool
		segs  int
	}{
		{media(sampleSegments, false), "224.84", true, 46},
		{media([]float64{10, 10, 4.5}, true), "24.5", false, 3},
		{[]string{"#EXTM3U", "#EXTINF:6.006,Intro", "a.ts", "#EXTINF:bad,", "b.ts", "#EXTINF:3.5", "c.ts", "#EXT-X-ENDLIST"}, "9.506", true, 3},
		{[]string{"#EXTM3U", "#EXT-X-ENDLIST"}, "0", true, 0},
	} {
		m := ParseMedia("https://a.example/x/i.m3u8", strings.Join(c.lines, "\r\n"))
		if ms(m.Duration) != c.sec || m.Ended != c.ended || len(m.Segments) != c.segs {
			t.Errorf("%v: %+v, want %s %v %d", c.lines, m, c.sec, c.ended, c.segs)
		}
	}

	// San Remote's sample (2026-10-24), a 720p upload.
	const base = "https://sfaqn01.virelios.live/hls2/KZ4JLnq7XNR2f/index_1280x720.m3u8"
	m := ParseMedia(base, "#EXTM3U\r\n#EXT-X-VERSION:6\r\n#EXT-X-TARGETDURATION:8\r\n#EXT-X-PLAYLIST-TYPE:VOD\r\n#EXTINF:8.333333,\r\nseg_1280x720_000.css\r\n#EXTINF:7.666667,\r\nseg_1280x720_001.css\r\n#EXT-X-ENDLIST\r\n")
	if len(m.Segments) != 2 || m.Segments[1] != "https://sfaqn01.virelios.live/hls2/KZ4JLnq7XNR2f/seg_1280x720_001.css" || m.Init != "" || m.Encryption != "" || ms(m.Duration) != "16" || !m.Ended {
		t.Errorf("media: %+v", m)
	}
	f := ParseMedia(base, "#EXTM3U\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXT-X-KEY:METHOD=NONE\n#EXTINF:4,\na.m4s\n")
	if f.Init != "https://sfaqn01.virelios.live/hls2/KZ4JLnq7XNR2f/init.mp4" || len(f.Segments) != 1 || f.Encryption != "" {
		t.Errorf("fragmented MP4: %+v", f)
	}
	e := ParseMedia(base, "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"k\"\n#EXTINF:4,\na.ts\n#EXT-X-KEY:METHOD=SAMPLE-AES\n")
	if e.Encryption != "AES-128" {
		t.Errorf("encrypted: %+v", e)
	}
}

func TestIsPlaylist(t *testing.T) {
	for in, want := range map[string]bool{"#EXTM3U\n": true, "\ufeff  #EXTM3U": true, "<html>blocked</html>": false, "": false} {
		if IsPlaylist([]byte(in)) != want {
			t.Errorf("%q: %v", in, !want)
		}
	}
}

// Quoted values keep their commas; names are upper-cased.
func TestAttrs(t *testing.T) {
	a := Attrs(`BANDWIDTH=3000000,CODECS="avc1.640020,mp4a.40.2",RESOLUTION=1280x720, frame-rate=30`)
	if a["BANDWIDTH"] != "3000000" || a["CODECS"] != "avc1.640020,mp4a.40.2" || a["RESOLUTION"] != "1280x720" || a["FRAME-RATE"] != "30" || len(a) != 4 {
		t.Errorf("%v", a)
	}
	if a := Attrs("NOEQUALS"); len(a) != 0 {
		t.Errorf("%v", a)
	}
}

func TestResolve(t *testing.T) {
	for _, c := range [][3]string{
		{"https://a.example/x/m.m3u8?t=1", "i.m3u8", "https://a.example/x/i.m3u8"},
		{"https://a.example/x/m.m3u8", "//b.example/i.m3u8", "https://b.example/i.m3u8"},
		{"https://a.example/x/m.m3u8", "bad%zz", "bad%zz"},
		{"%zz://", "i.m3u8", "i.m3u8"},
	} {
		if got := Resolve(c[0], c[1]); got != c[2] {
			t.Errorf("Resolve(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
