package pagetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	v1 "github.com/wargasipil/san_remote/gen/san/remote/v1"
	"github.com/wargasipil/san_remote/page"
)

// Uploader is a browser with one tab on Vidara, signed in and shown: it
// answers the calls of vidara.js's helpers a whole upload makes (state,
// nav, stage, choose, progress, exported, typeSearch, search, rows), so a
// test can run sites/vidara's Upload without a browser or a network. The
// uploaded video is UploadedCode, titled "clip".
type Uploader struct {
	page.Browser
	// Bars are what progress() answers while the page sends the file, one
	// per call. After them the page goes to the Export page; with Fail set
	// it shows Fail as Vidara's error instead; with Hold, the last bar stays.
	Bars []Bar
	Fail string
	Hold bool

	mu          sync.Mutex
	path, query string
	polls       int
}

// Bar is one answer of vidara.js progress(): the preview's bar and texts.
type Bar struct {
	Percent float64 `json:"percent"`
	Speed   string  `json:"speed"`
	Left    string  `json:"left"`
}

// UploadedCode is the video Uploader's Export page and My videos show.
const UploadedCode = "abcdef123"

func (b *Uploader) OpenTab(context.Context, *v1.OpenTabRequest) (*v1.OpenTabResponse, error) {
	return &v1.OpenTabResponse{Tab: &v1.Tab{Id: 1}}, nil
}

func (b *Uploader) CloseTab(context.Context, *v1.CloseTabRequest) (*v1.CloseTabResponse, error) {
	return &v1.CloseTabResponse{}, nil
}

func (b *Uploader) Screenshot(context.Context, *v1.ScreenshotRequest) (*v1.ScreenshotResponse, error) {
	return nil, errors.New("pagetest: no screenshots")
}

// Polls is how many progress() calls the page has had.
func (b *Uploader) Polls() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.polls
}

func (b *Uploader) Exec(_ context.Context, r *v1.ExecRequest) (*v1.ExecResponse, error) {
	if strings.Contains(r.GetCode(), "document.visibilityState") {
		return &v1.ExecResponse{ResultJson: "true"}, nil
	}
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
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.path == "" {
		b.path = "/index"
	}
	link := "https://vidara.to/v/" + UploadedCode
	type bar struct {
		Bar
		Path    string `json:"path"`
		Preview bool   `json:"preview"`
		Error   string `json:"error"`
	}
	var out any
	switch m[1] {
	case "state":
		out = map[string]any{"url": "https://vidara.to" + b.path, "path": b.path, "signedIn": true,
			"uploader": b.path == "/upload", "videos": b.path == "/files", "query": b.query}
	case "nav":
		b.path = str(0)
		out = true
	case "stage":
		out = 1
	case "choose":
		out = ""
	case "progress":
		switch {
		case b.polls < len(b.Bars):
			out = bar{Bar: b.Bars[b.polls], Path: "/upload", Preview: true}
		case b.Fail != "":
			out = bar{Path: "/upload", Preview: true, Error: b.Fail}
		case b.Hold && len(b.Bars) > 0:
			out = bar{Bar: b.Bars[len(b.Bars)-1], Path: "/upload", Preview: true}
		default:
			b.path = "/export"
			out = bar{Path: "/export"}
		}
		b.polls++
	case "exported":
		if b.path == "/export" {
			out = map[string]string{"url": link, "title": "clip"}
		}
	case "typeSearch":
		b.query = str(0)
		out = b.query
	case "search":
		out = true
	case "rows":
		out = []map[string]string{{"code": UploadedCode, "title": "clip", "url": link, "size": "10.00 MB", "status": "Processing"}}
	default:
		return nil, fmt.Errorf("pagetest: Uploader does not answer %s", m[1])
	}
	j, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return &v1.ExecResponse{ResultJson: string(j)}, nil
}
