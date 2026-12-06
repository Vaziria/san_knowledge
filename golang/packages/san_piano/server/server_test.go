package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	san_piano "github.com/wargasipil/san_piano"
	"github.com/wargasipil/san_piano/score"
)

// clock is a time the test moves by hand.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time  { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) set(t time.Time) { c.mu.Lock(); c.t = t; c.mu.Unlock() }

func newTest(t *testing.T, dir string, cfg Config) (*Server, *httptest.Server, *clock) {
	t.Helper()
	cfg.Dir = dir
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Date(2026, 12, 6, 20, 0, 0, 0, time.Local)}
	s.now = c.now
	s.files = fstest.MapFS{"index.html": {Data: []byte("<html>San Piano</html>")}}
	ts := httptest.NewServer(s.Handler()) // listens on 127.0.0.1 only
	t.Cleanup(ts.Close)
	return s, ts, c
}

// call sends a JSON request and decodes the answer into out (when not nil),
// failing the test unless the status is want.
func call(t *testing.T, ts *httptest.Server, method, path string, body any, want int, out any) {
	t.Helper()
	var r io.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		r = bytes.NewReader(data)
	}
	req, _ := http.NewRequest(method, ts.URL+path, r)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		t.Fatalf("%s %s: status %d, want %d: %s", method, path, resp.StatusCode, want, data)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("%s %s: %v: %s", method, path, err, data)
		}
	}
}

func settings120() score.Settings {
	s := score.DefaultSettings()
	s.BPM = 120
	return s
}

// play feeds a key held from beat to beat+length at 120 BPM, counted from
// the take's start.
func play(s *Server, start time.Time, pitch int, beat, length float64) {
	at := func(b float64) time.Time { return start.Add(time.Duration(b * 500 * float64(time.Millisecond))) }
	s.Feed(san_piano.Parse(0x90, byte(pitch), 90), at(beat))
	s.Feed(san_piano.Parse(0x80, byte(pitch), 64), at(beat+length*0.9))
}

func TestRecordAndSave(t *testing.T) {
	dir := t.TempDir()
	s, ts, c := newTest(t, dir, Config{})

	// Listen to the events as the page does.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/api/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	events := make(chan string, 100)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			if name, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
				events <- name
			}
		}
	}()
	waitFor := func(name string) {
		t.Helper()
		timeout := time.After(3 * time.Second)
		for {
			select {
			case got := <-events:
				if got == name {
					return
				}
			case <-timeout:
				t.Fatalf("no %q event", name)
			}
		}
	}
	waitFor("state")

	start := c.now()
	call(t, ts, "POST", "/api/record", map[string]any{"settings": settings120(), "lead": 0}, 200, nil)
	call(t, ts, "POST", "/api/record", map[string]any{"settings": settings120()}, http.StatusConflict, nil)
	play(s, start, 60, 4, 1)
	play(s, start, 62, 5, 1)
	play(s, start, 64, 6, 2)
	s.Feed(san_piano.Parse(0xB0, 64, 127), start.Add(3*time.Second))
	s.Feed(san_piano.Parse(0xF8, 0, 0), start.Add(3*time.Second)) // clock: not kept
	waitFor("midi")
	waitFor("score")

	c.set(start.Add(4 * time.Second))
	var stopped TakeView
	call(t, ts, "POST", "/api/stop", nil, 200, &stopped)
	if v := stopped.View; v.Notes != 3 || v.Measures != 1 || v.Start != 2 || !strings.Contains(v.MusicXML, "<step>E</step>") {
		t.Errorf("stopped view: %d notes, %d measures, start %v", v.Notes, v.Measures, v.Start)
	}
	if n := len(stopped.Take.Events); n != 7 {
		t.Errorf("%d events kept, want 7 (3 keys pressed and let go, and the pedal)", n)
	}
	if stopped.Take.Length != 4 {
		t.Errorf("length %v, want 4", stopped.Take.Length)
	}
	if _, err := os.Stat(filepath.Join(dir, unsavedFile)); err != nil {
		t.Errorf("the unsaved take is not kept: %v", err)
	}

	// An unsaved take is not thrown away by accident.
	call(t, ts, "POST", "/api/record", map[string]any{"settings": settings120()}, http.StatusConflict, nil)

	// Written again with a key of two sharps.
	two := 2
	retake := settings120()
	retake.Key = &two
	var again TakeView
	call(t, ts, "PUT", "/api/take", map[string]any{"settings": retake}, 200, &again)
	if again.View.Fifths != 2 || again.View.Guessed || !strings.Contains(again.View.MusicXML, "<fifths>2</fifths>") {
		t.Errorf("retake key: %+v", again.View.Key)
	}

	call(t, ts, "POST", "/api/songs", map[string]string{"name": "  "}, http.StatusBadRequest, nil)
	var song Song
	call(t, ts, "POST", "/api/songs", map[string]string{"name": "Lagu: baru?"}, 200, &song)
	if song.ID != "Lagu baru" || song.Name != "Lagu: baru?" || song.Notes != 3 || song.BPM != 120 {
		t.Errorf("saved %+v", song.SongInfo)
	}
	for _, ext := range songFiles {
		if _, err := os.Stat(filepath.Join(dir, "Lagu baru"+ext)); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, unsavedFile)); !os.IsNotExist(err) {
		t.Errorf("the unsaved take is still there after saving")
	}
	call(t, ts, "POST", "/api/songs", map[string]string{"name": "x"}, http.StatusNotFound, nil)

	// A second song with the same name gets its own files.
	c.set(start.Add(time.Minute))
	call(t, ts, "POST", "/api/record", map[string]any{"settings": settings120()}, 200, nil)
	play(s, start.Add(time.Minute), 67, 4, 4)
	c.set(start.Add(time.Minute + 5*time.Second))
	call(t, ts, "POST", "/api/stop", nil, 200, nil)
	var second Song
	call(t, ts, "POST", "/api/songs", map[string]string{"name": "Lagu: baru?"}, 200, &second)
	if second.ID != "Lagu baru (2)" {
		t.Errorf("second id %q", second.ID)
	}

	var list []SongInfo
	call(t, ts, "GET", "/api/songs", nil, 200, &list)
	if len(list) != 2 || list[0].ID != "Lagu baru (2)" || list[1].ID != "Lagu baru" {
		t.Errorf("list %+v", list)
	}

	var got Song
	call(t, ts, "GET", "/api/songs/Lagu%20baru", nil, 200, &got)
	if got.View.Fifths != 2 || len(got.Files) != 3 {
		t.Errorf("got %+v", got.View)
	}

	// Rename, then write with a guessed key.
	var renamed Song
	call(t, ts, "PUT", "/api/songs/Lagu%20baru", map[string]any{"name": "Hujan"}, 200, &renamed)
	if renamed.ID != "Hujan" || renamed.Name != "Hujan" {
		t.Errorf("renamed %+v", renamed.SongInfo)
	}
	if _, err := os.Stat(filepath.Join(dir, "Lagu baru.json")); !os.IsNotExist(err) {
		t.Errorf("old files left after the rename")
	}
	var guessed Song
	call(t, ts, "PUT", "/api/songs/Hujan", map[string]any{"settings": settings120()}, 200, &guessed)
	if !guessed.View.Guessed || guessed.View.Key != "C major" {
		t.Errorf("guessed key %q", guessed.View.Key)
	}
	bad := settings120()
	bad.Grid = 3
	call(t, ts, "PUT", "/api/songs/Hujan", map[string]any{"settings": bad}, http.StatusBadRequest, nil)

	// Download.
	resp2, err := http.Get(ts.URL + "/api/songs/Hujan/file/mid")
	if err != nil {
		t.Fatal(err)
	}
	mid, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if !bytes.HasPrefix(mid, []byte("MThd")) || !strings.Contains(resp2.Header.Get("Content-Disposition"), "Hujan.mid") {
		t.Errorf("download: %q, %q", mid[:min(4, len(mid))], resp2.Header.Get("Content-Disposition"))
	}
	call(t, ts, "GET", "/api/songs/Hujan/file/exe", nil, http.StatusNotFound, nil)

	// Delete.
	call(t, ts, "DELETE", "/api/songs/Hujan", nil, 200, nil)
	call(t, ts, "GET", "/api/songs/Hujan", nil, http.StatusNotFound, nil)
	for _, ext := range songFiles {
		if _, err := os.Stat(filepath.Join(dir, "Hujan"+ext)); !os.IsNotExist(err) {
			t.Errorf("Hujan%s is still there", ext)
		}
	}
	// Nothing outside the folder can be named.
	for _, p := range []string{"/api/songs/..%2F..%2Fx", "/api/songs/.unsaved", "/api/songs/a%5Cb"} {
		call(t, ts, "GET", p, nil, http.StatusNotFound, nil)
	}
}

func TestUnsavedTakeSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	s, ts, c := newTest(t, dir, Config{})
	start := c.now()
	call(t, ts, "POST", "/api/record", map[string]any{"settings": settings120()}, 200, nil)
	play(s, start, 72, 4, 2)
	c.set(start.Add(4 * time.Second))
	call(t, ts, "POST", "/api/stop", nil, 200, nil)

	_, ts2, _ := newTest(t, dir, Config{})
	var st State
	call(t, ts2, "GET", "/api/state", nil, 200, &st)
	if st.Take == nil || st.Take.View.Notes != 1 || st.Recording {
		t.Fatalf("state after restart: %+v", st)
	}
	// Thrown away, it is gone for good.
	call(t, ts2, "DELETE", "/api/take", nil, 200, nil)
	_, ts3, _ := newTest(t, dir, Config{})
	call(t, ts3, "GET", "/api/state", nil, 200, &st)
	if st.Take != nil {
		t.Errorf("thrown-away take came back")
	}
}

func TestReplaceUnsavedTake(t *testing.T) {
	s, ts, c := newTest(t, t.TempDir(), Config{})
	start := c.now()
	call(t, ts, "POST", "/api/record", map[string]any{"settings": settings120()}, 200, nil)
	play(s, start, 72, 4, 2)
	call(t, ts, "POST", "/api/stop", nil, 200, nil)
	call(t, ts, "POST", "/api/record", map[string]any{"settings": settings120(), "replace": true, "lead": 250}, 200, nil)
	// The lead puts the take's start a quarter second ahead.
	s.Feed(san_piano.Parse(0x90, 60, 90), start.Add(time.Second))
	var st State
	call(t, ts, "GET", "/api/state", nil, 200, &st)
	if !st.Recording || len(st.Take.Take.Events) != 1 || st.Take.Take.Events[0].T != 0.75 {
		t.Errorf("state %+v", st.Take.Take.Events)
	}
}

func TestTestInput(t *testing.T) {
	_, off, _ := newTest(t, t.TempDir(), Config{})
	call(t, off, "POST", "/api/test/midi", map[string]int{"status": 0x90, "data1": 60, "data2": 90}, http.StatusNotFound, nil)

	s, on, c := newTest(t, t.TempDir(), Config{TestInput: true})
	call(t, on, "POST", "/api/record", map[string]any{"settings": settings120()}, 200, nil)
	c.set(c.now().Add(2 * time.Second))
	call(t, on, "POST", "/api/test/midi", map[string]int{"status": 0x90, "data1": 60, "data2": 90}, 200, nil)
	s.mu.Lock()
	evs := s.rec.take.Events
	s.mu.Unlock()
	if len(evs) != 1 || evs[0] != (score.Event{T: 2, Type: score.On, Note: 60, Vel: 90}) {
		t.Errorf("events %+v", evs)
	}
}

func TestBadSettings(t *testing.T) {
	_, ts, _ := newTest(t, t.TempDir(), Config{})
	bad := settings120()
	bad.BPM = 1000
	call(t, ts, "POST", "/api/record", map[string]any{"settings": bad}, http.StatusBadRequest, nil)
	call(t, ts, "POST", "/api/stop", nil, http.StatusConflict, nil)
	call(t, ts, "PUT", "/api/take", map[string]any{"settings": settings120()}, http.StatusNotFound, nil)
	call(t, ts, "GET", "/api/nothing", nil, http.StatusNotFound, nil)
}

func TestPage(t *testing.T) {
	_, ts, _ := newTest(t, t.TempDir(), Config{})
	for path, want := range map[string]int{"/": 200, "/songs/x": 200, "/assets/missing.js": 404} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("GET %s: %d, want %d", path, resp.StatusCode, want)
		}
	}
}

func TestFileID(t *testing.T) {
	cases := map[string]string{
		"Lagu baru":       "Lagu baru",
		"  Lagu:  baru? ": "Lagu baru",
		`a/b\c*d`:         "a b c d",
		"song.":           "song",
		"...":             "Untitled",
		".hidden":         "Untitled.hidden",
		"CON":             "_CON",
		"con.txt":         "_con.txt",
		"Kasih ♥ Ibu":     "Kasih ♥ Ibu",
		"":                "Untitled",
	}
	for in, want := range cases {
		if got := fileID(in); got != want {
			t.Errorf("fileID(%q) = %q, want %q", in, got, want)
		}
	}
	if got := fileID(strings.Repeat("ab", 100)); len(got) != 80 {
		t.Errorf("long name: %d characters", len(got))
	}
}

func TestEdits(t *testing.T) {
	dir := t.TempDir()
	s, ts, c := newTest(t, dir, Config{})
	start := c.now()
	call(t, ts, "POST", "/api/record", map[string]any{"settings": settings120()}, 200, nil)
	play(s, start, 60, 4, 1)
	play(s, start, 64, 5, 1)
	c.set(start.Add(4 * time.Second))
	var tv TakeView
	call(t, ts, "POST", "/api/stop", nil, 200, &tv)
	want := []score.Written{{Pitch: 60, Start: 0, Dur: 4, Vel: 90}, {Pitch: 64, Start: 4, Dur: 4, Vel: 90}}
	if fmt.Sprint(tv.View.Written) != fmt.Sprint(want) || tv.View.Edited {
		t.Fatalf("written %v, edited %v", tv.View.Written, tv.View.Edited)
	}

	// Edit the unsaved take: E4 becomes F#4 and a bar is added.
	edits := score.Edits{Bars: 2, Notes: []score.Written{want[0], {Pitch: 66, Start: 4, Dur: 8, Vel: 90}}}
	call(t, ts, "PUT", "/api/take", map[string]any{"edited": edits}, 200, &tv)
	if !tv.View.Edited || tv.View.Measures != 2 || !strings.Contains(tv.View.MusicXML, "<step>F</step><alter>1</alter>") {
		t.Errorf("edited take: edited %v, %d bars", tv.View.Edited, tv.View.Measures)
	}
	// Settings alone keep the edits; tempo and shortest note can't change
	// while there are edits.
	set := settings120()
	set.Beats = 3
	call(t, ts, "PUT", "/api/take", map[string]any{"settings": set}, 200, &tv)
	if !tv.View.Edited || !strings.Contains(tv.View.MusicXML, "<beats>3</beats>") {
		t.Errorf("settings dropped the edits")
	}
	set.Beats = 4
	call(t, ts, "PUT", "/api/take", map[string]any{"settings": set}, 200, nil)
	for _, f := range []func(*score.Settings){func(s *score.Settings) { s.BPM = 100 }, func(s *score.Settings) { s.Grid = 8 }} {
		locked := settings120()
		f(&locked)
		call(t, ts, "PUT", "/api/take", map[string]any{"settings": locked}, http.StatusBadRequest, nil)
	}
	// ...unless the same request throws the edits away.
	set.Grid = 8
	call(t, ts, "PUT", "/api/take", map[string]any{"settings": set, "edited": nil}, 200, &tv)
	if tv.View.Edited {
		t.Errorf("edits kept")
	}
	set.Grid = 16
	call(t, ts, "PUT", "/api/take", map[string]any{"settings": set}, 200, nil)
	call(t, ts, "PUT", "/api/take", map[string]any{"edited": edits}, 200, &tv)
	bad := score.Edits{Notes: []score.Written{{Pitch: 200, Start: 0, Dur: 4, Vel: 90}}}
	call(t, ts, "PUT", "/api/take", map[string]any{"edited": bad}, http.StatusBadRequest, nil)

	var song Song
	call(t, ts, "POST", "/api/songs", map[string]string{"name": "Edit"}, 200, &song)
	if !song.View.Edited || song.Take.Edited == nil {
		t.Fatalf("saved song lost its edits")
	}
	data, _ := os.ReadFile(filepath.Join(dir, "Edit.json"))
	if !strings.Contains(string(data), `"edited"`) {
		t.Errorf("Edit.json has no edits")
	}

	// The .mxl is made on request.
	resp, err := http.Get(ts.URL + "/api/songs/Edit/file/mxl")
	if err != nil {
		t.Fatal(err)
	}
	mxl, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !bytes.HasPrefix(mxl, []byte("PK")) || !bytes.Contains(mxl, []byte("mimetype")) {
		t.Errorf("mxl: %d %q", resp.StatusCode, mxl[:min(8, len(mxl))])
	}

	// Undo all edits: back to what was played.
	var undone Song // a fresh one: decoding keeps fields the answer leaves out
	call(t, ts, "PUT", "/api/songs/Edit", map[string]any{"edited": nil}, 200, &undone)
	if undone.View.Edited || undone.Take.Edited != nil || fmt.Sprint(undone.View.Written) != fmt.Sprint(want) {
		t.Errorf("after undoing the edits: %v", undone.View.Written)
	}
	call(t, ts, "PUT", "/api/songs/Edit", map[string]any{"edited": edits}, 200, &song)
	if !song.View.Edited {
		t.Errorf("song edits not kept")
	}
}
