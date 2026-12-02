package san_ai_bridge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// testPNG and testJPEG are the first bytes of a png and a jpeg: enough for
// their type.
var (
	testPNG  = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01")
	testJPEG = []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01")
)

func pngURL(data []byte) string {
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
}

// A request's images are saved as files, image-<n>.<ext>, each message
// getting its own: a data: URL decoded, a link downloaded; what is not an
// image, too big, or not there fails, saving nothing; remove takes them
// away.
func TestSaveImages(t *testing.T) {
	big := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/b.jpg":
			w.Write(testJPEG)
		case "/big":
			w.Write(testPNG)
			w.Write(make([]byte, MaxImage))
			big = true
		case "/slow":
			time.Sleep(300 * time.Millisecond)
			w.Write(testPNG)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	body := func(urls ...string) []byte {
		var parts []string
		for _, u := range urls {
			parts = append(parts, `{"type": "image_url", "image_url": {"url": "`+u+`"}}`)
		}
		return []byte(`{"messages": [{"role": "user", "content": [{"type": "text", "text": "Look"}, ` + strings.Join(parts, ", ") + `]}]}`)
	}
	_, turns, err := ParseRequest([]byte(`{"messages": [{"role": "user", "content": [{"type": "image_url", "image_url": {"url": "`+pngURL(testPNG)+`"}}]},
		{"role": "assistant", "content": "A pixel."}, {"role": "user", "content": [{"type": "text", "text": "And this?"}, {"type": "image_url", "image_url": "`+srv.URL+`/b.jpg"}]}]}`), false)
	if err != nil {
		t.Fatal(err)
	}
	remove, err := SaveImages(context.Background(), turns)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns[0].Images) != 1 || len(turns[1].Images) != 0 || len(turns[2].Images) != 1 ||
		filepath.Base(turns[0].Images[0]) != "image-1.png" || filepath.Base(turns[2].Images[0]) != "image-2.jpg" ||
		turns[0].Content != "[image 1]" || turns[2].Content != "And this?\n[image 2]" || ImageCount(turns) != 2 {
		t.Fatalf("turns: %+v", turns)
	}
	for path, want := range map[string][]byte{turns[0].Images[0]: testPNG, turns[2].Images[0]: testJPEG} {
		if got, err := os.ReadFile(path); err != nil || string(got) != string(want) {
			t.Errorf("%s: %q, %v", path, got, err)
		}
	}
	dir := filepath.Dir(turns[0].Images[0])
	remove()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the folder is still there: %v", err)
	}

	ImageFetchTimeout = 100 * time.Millisecond
	defer func() { ImageFetchTimeout = 30 * time.Second }()
	for name, c := range map[string]struct {
		urls []string
		err  string
	}{
		"not an image":   {[]string{"data:text/plain;base64," + base64.StdEncoding.EncodeToString([]byte("hello there"))}, "image 1 is text/plain; charset=utf-8: give a png, jpeg, webp or gif image"},
		"not base64":     {[]string{"data:image/png,abc"}, "a data: URL must hold the image in base64"},
		"bad base64":     {[]string{"data:image/png;base64,!!!"}, "its base64 does not decode"},
		"a file path":    {[]string{"C:/Users/x/a.png"}, "give a data: URL"},
		"not found":      {[]string{srv.URL + "/gone.png"}, "404 Not Found"},
		"too big":        {[]string{srv.URL + "/big"}, "is more than 20 MB"},
		"too slow":       {[]string{srv.URL + "/slow"}, "download"},
		"the second one": {[]string{srv.URL + "/b.jpg", "data:image/png,abc"}, "image 2: a data: URL must hold"},
	} {
		_, turns, err := ParseRequest(body(c.urls...), false)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		before, _ := filepath.Glob(filepath.Join(os.TempDir(), "san_ai_bridge-*"))
		remove, err := SaveImages(context.Background(), turns)
		after, _ := filepath.Glob(filepath.Join(os.TempDir(), "san_ai_bridge-*"))
		if err == nil || !strings.Contains(err.Error(), c.err) || len(after) != len(before) {
			t.Errorf("%s: %v (want %q), folders %d then %d", name, err, c.err, len(before), len(after))
		}
		remove()
	}
	if !big {
		t.Error("the big image was not asked for")
	}
	// No images: no folder.
	_, turns, _ = ParseRequest([]byte(`{"messages": [{"role": "user", "content": "hi"}]}`), false)
	if remove, err := SaveImages(context.Background(), turns); err != nil || HasImages(turns) {
		t.Errorf("none: %v", err)
	} else {
		remove()
	}
}

// A request's body as a run or a log keeps it leaves the images' base64
// out.
func TestWithoutImageData(t *testing.T) {
	long := strings.Repeat("QUJD", 100)
	in := `{"model": "m", "messages": [{"role": "user", "content": [{"type": "image_url", "image_url": {"url": "data:image/png;base64,` + long + `"}}, {"type": "text", "text": "data:short,x"}]}]}`
	var got map[string]any
	if err := json.Unmarshal(WithoutImageData([]byte(in)), &got); err != nil {
		t.Fatal(err)
	}
	part := got["messages"].([]any)[0].(map[string]any)["content"].([]any)
	if u := part[0].(map[string]any)["image_url"].(map[string]any)["url"]; u != "data:image/png;base64,… (400 characters)" || part[1].(map[string]any)["text"] != "data:short,x" || got["model"] != "m" {
		t.Errorf("stripped: %v", got)
	}
	if b := []byte(`{"messages": []}`); string(WithoutImageData(b)) != string(b) {
		t.Error("no data: URL: as it came")
	}
}

// An ask sends all of the conversation's images into a new chat (the
// newest MaxAskImages), and those after the last assistant message into a
// chat that goes on.
func TestAskImages(t *testing.T) {
	log := &recorder{}
	turns := []Message{
		{Role: "user", Images: []string{"/1.png", "/2.png"}},
		{Role: "assistant"},
		{Role: "user", Images: []string{"/3.png"}},
		{Role: "user", Images: []string{"/4.png"}},
	}
	if got := AskImages(turns, true, log); !reflect.DeepEqual(got, []string{"/1.png", "/2.png", "/3.png", "/4.png"}) {
		t.Errorf("method 1: %v", got)
	}
	if got := AskImages(turns, false, log); !reflect.DeepEqual(got, []string{"/3.png", "/4.png"}) {
		t.Errorf("method 2: %v", got)
	}
	if got := AskImages(turns[:2], false, log); got != nil {
		t.Errorf("method 2, none new: %v", got)
	}
	var many []Message
	for i := range 12 {
		many = append(many, Message{Role: "user", Images: []string{"/" + strconv.Itoa(i) + ".png"}})
	}
	if got := AskImages(many, true, log); len(got) != MaxAskImages || got[0] != "/2.png" || !strings.Contains(log.text(), "only the newest 10 go") {
		t.Errorf("many: %v %v", got, log.lines)
	}
}
