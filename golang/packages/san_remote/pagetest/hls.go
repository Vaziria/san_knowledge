package pagetest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	v1 "github.com/wargasipil/san_remote/gen/san/remote/v1"
	"github.com/wargasipil/san_remote/page"
)

// HLS is a browser with one tab, whose pages are a Vidara video's page and
// its player playing an HLS stream: it answers the calls of vidara.js's
// download helpers (player, gone, stream, playlist, load, piece, drop), so
// a test can run sites/vidara's Download without a browser or a network.
type HLS struct {
	page.Browser
	// Title is the video's title on its page.
	Title string
	// Init is the stream's init segment (fragmented MP4), nil for an
	// MPEG-TS stream.
	Init []byte
	// Segments are the media segments, in order.
	Segments [][]byte
	// Delay is how long each media segment takes to load.
	Delay time.Duration
	// Fail, when not 0, is the media segment (1-based) whose load fails
	// with FailErr, on every try.
	Fail    int
	FailErr error

	mu     sync.Mutex
	loaded map[string][]byte
	loads  int
}

// The stream's addresses.
const (
	hlsMaster = "https://cdn.test/v/master.m3u8"
	hlsMedia  = "https://cdn.test/v/720.m3u8"
)

// helperCall is the end of the code page.Session.Call runs.
var helperCall = regexp.MustCompile(`\.(\w+)\(([^\n]*)\);$`)

func (b *HLS) OpenTab(context.Context, *v1.OpenTabRequest) (*v1.OpenTabResponse, error) {
	return &v1.OpenTabResponse{Tab: &v1.Tab{Id: 1}}, nil
}

func (b *HLS) Navigate(context.Context, *v1.NavigateRequest) (*v1.NavigateResponse, error) {
	return &v1.NavigateResponse{}, nil
}

func (b *HLS) CloseTab(context.Context, *v1.CloseTabRequest) (*v1.CloseTabResponse, error) {
	return &v1.CloseTabResponse{}, nil
}

func (b *HLS) Screenshot(context.Context, *v1.ScreenshotRequest) (*v1.ScreenshotResponse, error) {
	return nil, fmt.Errorf("pagetest: no screenshots")
}

// Loads is how many segment loads the page has had (tries included).
func (b *HLS) Loads() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.loads
}

func (b *HLS) Exec(ctx context.Context, r *v1.ExecRequest) (*v1.ExecResponse, error) {
	m := helperCall.FindStringSubmatch(r.GetCode())
	if m == nil {
		return nil, fmt.Errorf("pagetest: not a helper call: %.80s", r.GetCode())
	}
	var args []json.RawMessage
	if err := json.Unmarshal([]byte("["+m[2]+"]"), &args); err != nil {
		return nil, fmt.Errorf("pagetest: %s(%.80s): %v", m[1], m[2], err)
	}
	str := func(i int) string {
		var s string
		if i < len(args) {
			json.Unmarshal(args[i], &s)
		}
		return s
	}
	num := func(i int) int {
		var n int
		if i < len(args) {
			json.Unmarshal(args[i], &n)
		}
		return n
	}
	var out any
	switch m[1] {
	case "player":
		out = map[string]string{"src": "https://player.test/e/" + str(0), "title": b.Title}
	case "gone":
		out = false
	case "stream":
		out = hlsMaster
	case "playlist":
		out = b.playlist(str(0))
	case "load":
		n, err := b.load(ctx, str(0), str(1))
		if err != nil {
			return nil, err
		}
		out = n
	case "piece":
		b.mu.Lock()
		data := b.loaded[str(0)]
		b.mu.Unlock()
		from, to := num(1), min(num(2), len(data))
		out = base64.StdEncoding.EncodeToString(data[from:to])
	case "drop":
		b.mu.Lock()
		delete(b.loaded, str(0))
		b.mu.Unlock()
	default:
		return nil, fmt.Errorf("pagetest: HLS does not answer %s", m[1])
	}
	j, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return &v1.ExecResponse{ResultJson: string(j)}, nil
}

func (b *HLS) playlist(u string) string {
	if u == hlsMaster {
		return "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360\n360.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=3000000,RESOLUTION=1280x720\n720.m3u8\n"
	}
	var s strings.Builder
	s.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:4\n")
	if b.Init != nil {
		s.WriteString("#EXT-X-MAP:URI=\"init.mp4\"\n")
	}
	for i := range b.Segments {
		fmt.Fprintf(&s, "#EXTINF:4.0,\nseg%d.ts\n", i)
	}
	s.WriteString("#EXT-X-ENDLIST\n")
	return s.String()
}

func (b *HLS) load(ctx context.Context, id, u string) (int, error) {
	b.mu.Lock()
	b.loads++
	b.mu.Unlock()
	var data []byte
	switch name := strings.TrimPrefix(u, "https://cdn.test/v/"); {
	case name == "init.mp4" && b.Init != nil:
		data = b.Init
	case strings.HasPrefix(name, "seg"):
		i, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "seg"), ".ts"))
		if err != nil || i < 0 || i >= len(b.Segments) {
			return 0, fmt.Errorf("pagetest: no segment %s", u)
		}
		if err := page.Sleep(ctx, b.Delay); err != nil {
			return 0, err
		}
		if b.Fail == i+1 {
			return 0, b.FailErr
		}
		data = b.Segments[i]
	default:
		return 0, fmt.Errorf("pagetest: no segment %s", u)
	}
	b.mu.Lock()
	if b.loaded == nil {
		b.loaded = map[string][]byte{}
	}
	b.loaded[id] = data
	b.mu.Unlock()
	return len(data), nil
}
