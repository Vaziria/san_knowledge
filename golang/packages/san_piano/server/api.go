package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	san_piano "github.com/wargasipil/san_piano"
	"github.com/wargasipil/san_piano/score"
)

// Handler serves the page and its API:
//
//	GET    /api/state                     the piano, the recording, the unsaved take
//	GET    /api/events                    server-sent events: device, midi, score, state
//	POST   /api/record                    {settings, lead, replace}: start a take
//	POST   /api/stop                      stop it; it becomes the unsaved take
//	PUT    /api/take                      {settings, edited}: write the unsaved take again
//	DELETE /api/take                      throw the unsaved take away
//	POST   /api/songs                     {name}: save the unsaved take as a song
//	GET    /api/songs                     the saved songs, newest first
//	GET    /api/songs/{id}                one song with its take and score
//	PUT    /api/songs/{id}                {name, settings, edited}: rename it or write it again
//	DELETE /api/songs/{id}                delete its three files
//	GET    /api/songs/{id}/file/{kind}    download its mid, musicxml, mxl or json
//	POST   /api/songs/{id}/reveal         show it in Explorer
//	POST   /api/test/midi                 {status, data1, data2}: play a message (Config.TestInput)
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/state", s.handleState)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("POST /api/record", s.handleRecord)
	mux.HandleFunc("POST /api/stop", s.handleStop)
	mux.HandleFunc("PUT /api/take", s.handleRetake)
	mux.HandleFunc("DELETE /api/take", s.handleDiscard)
	mux.HandleFunc("POST /api/songs", s.handleSave)
	mux.HandleFunc("GET /api/songs", s.handleList)
	mux.HandleFunc("GET /api/songs/{id}", s.handleGet)
	mux.HandleFunc("PUT /api/songs/{id}", s.handleUpdate)
	mux.HandleFunc("DELETE /api/songs/{id}", s.handleDelete)
	mux.HandleFunc("GET /api/songs/{id}/file/{kind}", s.handleFile)
	mux.HandleFunc("POST /api/songs/{id}/reveal", s.handleReveal)
	if s.cfg.TestInput {
		mux.HandleFunc("POST /api/test/midi", s.handleTestMIDI)
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		fail(w, http.StatusNotFound, "no such API: "+r.Method+" "+r.URL.Path)
	})
	mux.Handle("/", page(s.files))
	return mux
}

// State is what the page needs when it opens.
type State struct {
	Device      string `json:"device"`       // the piano's name, "" when none
	DeviceError string `json:"device_error"` // why there is none
	Dir         string `json:"dir"`          // where songs are saved
	Recording   bool   `json:"recording"`
	// Take is the take being recorded, or the last one stopped and not
	// saved yet; nil when there is neither.
	Take      *TakeView `json:"take"`
	TestInput bool      `json:"test_input"`
}

// TakeView is a take with its score.
type TakeView struct {
	Take score.Take `json:"take"`
	View View       `json:"view"`
	// Elapsed is how long the take has been recording, in seconds.
	Elapsed float64 `json:"elapsed,omitempty"`
}

func (s *Server) state() State {
	s.mu.Lock()
	st := State{Device: s.device, DeviceError: s.deviceErr, Dir: s.cfg.Dir, Recording: s.rec != nil, TestInput: s.cfg.TestInput}
	var t *score.Take
	until := 0.0
	if s.rec != nil {
		c := s.rec.take
		c.Events = append([]score.Event(nil), c.Events...)
		t, until = &c, s.now().Sub(s.rec.start).Seconds()
	} else if s.last != nil {
		c := *s.last
		t, until = &c, c.Length
	}
	s.mu.Unlock()
	if t != nil {
		st.Take = &TakeView{Take: *t, View: render(*t, until, "New take")}
		if st.Recording {
			st.Take.Elapsed = until
		}
	}
	return st
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) { reply(w, s.state()) }

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		fail(w, http.StatusInternalServerError, "streaming is not supported")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	ch := make(chan message, 256)
	s.subscribe(ch)
	defer s.unsubscribe(ch)

	write := func(m message) bool {
		_, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", m.event, m.data)
		flusher.Flush()
		return err == nil
	}
	first, _ := json.Marshal(s.state())
	if !write(message{"state", first}) {
		return
	}
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case m := <-ch:
			if !write(m) {
				return
			}
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Server) handleRecord(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Settings score.Settings `json:"settings"`
		// Lead is how long from now the count-in's first click sounds, in
		// milliseconds: the page schedules it ahead and adds the sound
		// card's delay.
		Lead float64 `json:"lead"`
		// Replace throws away a take that was stopped and not saved.
		Replace bool `json:"replace"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if err := req.Settings.Check(); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	switch {
	case s.rec != nil:
		s.mu.Unlock()
		fail(w, http.StatusConflict, "already recording")
		return
	case s.last != nil && !req.Replace:
		s.mu.Unlock()
		fail(w, http.StatusConflict, "the last take is not saved: save it or throw it away first")
		return
	}
	now := s.now()
	lead := time.Duration(min(max(req.Lead, 0), 2000) * float64(time.Millisecond))
	s.last = nil
	s.rec = &recording{
		start: now.Add(lead),
		take: score.Take{Version: 1, Created: now, Device: s.device, Settings: req.Settings,
			Events: []score.Event{}},
	}
	s.mu.Unlock()
	os.Remove(filepath.Join(s.cfg.Dir, unsavedFile))
	s.cfg.Logf("recording at %.0f BPM, %d/%d", req.Settings.BPM, req.Settings.Beats, req.Settings.BeatType)
	st := s.state()
	s.broadcast("state", st)
	reply(w, st)
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	rec := s.rec
	if rec == nil {
		s.mu.Unlock()
		fail(w, http.StatusConflict, "not recording")
		return
	}
	if rec.pending != nil {
		rec.pending.Stop()
	}
	t := rec.take
	t.Length = max(s.now().Sub(rec.start).Seconds(), 0)
	t.Length = float64(int(t.Length*1000)) / 1000
	s.rec, s.last = nil, &t
	s.mu.Unlock()
	s.keepUnsaved(t)
	s.cfg.Logf("stopped after %.1f s, %d events", t.Length, len(t.Events))
	st := s.state()
	s.broadcast("state", st)
	reply(w, st.Take)
}

// keepUnsaved writes the unsaved take to the folder, so a restart keeps it.
func (s *Server) keepUnsaved(t score.Take) {
	if data, err := json.Marshal(t); err == nil {
		writeFile(filepath.Join(s.cfg.Dir, unsavedFile), data)
	}
}

// change is a request to write a take again: new settings, hand edits, or
// both. Edited left out keeps the take's edits; null throws them away.
type change struct {
	Settings *score.Settings `json:"settings"`
	Edited   json.RawMessage `json:"edited"`
}

// apply checks the change and makes it on t. While a take has hand edits,
// its tempo and shortest note stay as they are: they say where the played
// notes fall on the beats, so changing them and then throwing the edits away
// would put what was played on the wrong beats.
func (c change) apply(t *score.Take) error {
	before := t.Settings
	if c.Settings != nil {
		if err := c.Settings.Check(); err != nil {
			return err
		}
		t.Settings = *c.Settings
	}
	switch {
	case len(c.Edited) == 0:
	case string(c.Edited) == "null":
		t.Edited = nil
	default:
		var e score.Edits
		if err := json.Unmarshal(c.Edited, &e); err != nil {
			return fmt.Errorf("edited: %w", err)
		}
		if err := e.Check(t.Settings); err != nil {
			return fmt.Errorf("edited: %w", err)
		}
		if e.Notes == nil {
			e.Notes = []score.Written{}
		}
		t.Edited = &e
	}
	if t.Edited != nil && (t.Settings.BPM != before.BPM || t.Settings.Grid != before.Grid) {
		return errors.New("the notes were edited by hand, so tempo and shortest note stay as they are: undo all edits first")
	}
	return nil
}

func (s *Server) handleRetake(w http.ResponseWriter, r *http.Request) {
	var req change
	if !readJSON(w, r, &req) {
		return
	}
	s.mu.Lock()
	if s.last == nil {
		s.mu.Unlock()
		fail(w, http.StatusNotFound, "there is no unsaved take")
		return
	}
	t := *s.last
	if err := req.apply(&t); err != nil {
		s.mu.Unlock()
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.last = &t
	s.mu.Unlock()
	s.keepUnsaved(t)
	reply(w, TakeView{Take: t, View: render(t, t.Length, "New take")})
}

func (s *Server) handleDiscard(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.last = nil
	s.mu.Unlock()
	os.Remove(filepath.Join(s.cfg.Dir, unsavedFile))
	st := s.state()
	s.broadcast("state", st)
	reply(w, st)
}

func (s *Server) handleSave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		fail(w, http.StatusBadRequest, "give the song a name")
		return
	}
	s.mu.Lock()
	if s.last == nil {
		s.mu.Unlock()
		fail(w, http.StatusNotFound, "there is no unsaved take")
		return
	}
	t := *s.last
	s.mu.Unlock()
	t.Name = name

	s.songsMu.Lock()
	song, err := s.writeSong(s.freeID(name, ""), t)
	s.songsMu.Unlock()
	if err != nil {
		fail(w, http.StatusInternalServerError, "saving: "+err.Error())
		return
	}
	s.mu.Lock()
	s.last = nil
	s.mu.Unlock()
	os.Remove(filepath.Join(s.cfg.Dir, unsavedFile))
	s.cfg.Logf("saved %s", song.Files[0])
	s.broadcast("state", s.state())
	s.broadcast("songs", nil)
	reply(w, song)
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	s.songsMu.Lock()
	list, err := s.listSongs()
	s.songsMu.Unlock()
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	reply(w, list)
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.songsMu.Lock()
	t, err := s.readSong(id)
	s.songsMu.Unlock()
	if songFailed(w, err) {
		return
	}
	reply(w, s.song(id, t))
}

func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		change
		Name *string `json:"name"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	id := r.PathValue("id")
	s.songsMu.Lock()
	defer s.songsMu.Unlock()
	t, err := s.readSong(id)
	if songFailed(w, err) {
		return
	}
	if err := req.change.apply(&t); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	newID := id
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			fail(w, http.StatusBadRequest, "give the song a name")
			return
		}
		t.Name, newID = name, s.freeID(name, id)
	}
	song, err := s.writeSong(newID, t)
	if err != nil {
		fail(w, http.StatusInternalServerError, "saving: "+err.Error())
		return
	}
	if newID != id {
		for _, ext := range songFiles {
			os.Remove(s.path(id, ext))
		}
		s.cfg.Logf("renamed %s to %s", id, newID)
	}
	s.broadcast("songs", nil)
	reply(w, song)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	s.songsMu.Lock()
	err := s.deleteSong(r.PathValue("id"))
	s.songsMu.Unlock()
	if songFailed(w, err) {
		return
	}
	s.cfg.Logf("deleted %s", r.PathValue("id"))
	s.broadcast("songs", nil)
	reply(w, map[string]bool{"ok": true})
}

func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	id, kind := r.PathValue("id"), r.PathValue("kind")
	types := map[string]string{
		"mid":      "audio/midi",
		"musicxml": "application/vnd.recordare.musicxml+xml",
		"mxl":      "application/vnd.recordare.musicxml",
		"json":     "application/json",
	}
	if types[kind] == "" || !validID(id) {
		fail(w, http.StatusNotFound, "no such file")
		return
	}
	var data []byte
	var err error
	s.songsMu.Lock()
	if kind == "mxl" {
		// Compressed MusicXML is made when it is asked for, not kept.
		var t score.Take
		if t, err = s.readSong(id); err == nil {
			data = score.Build(t, t.Length).MXL(t.Name)
		}
	} else {
		data, err = os.ReadFile(s.path(id, "."+kind))
	}
	s.songsMu.Unlock()
	if err != nil {
		fail(w, http.StatusNotFound, "no such file")
		return
	}
	w.Header().Set("Content-Type", types[kind])
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", pathEscape(id+"."+kind)))
	w.Write(data)
}

func (s *Server) handleReveal(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.readSong(id); songFailed(w, err) {
		return
	}
	if runtime.GOOS != "windows" {
		fail(w, http.StatusNotImplemented, "showing a file is only done on Windows")
		return
	}
	// Explorer answers 1 even when it worked, so its exit status says nothing.
	exec.Command("explorer.exe", "/select,"+filepath.FromSlash(s.path(id, ".musicxml"))).Start()
	reply(w, map[string]bool{"ok": true})
}

func (s *Server) handleTestMIDI(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Status, Data1, Data2 byte
	}
	if !readJSON(w, r, &req) {
		return
	}
	s.Feed(san_piano.Parse(req.Status, req.Data1, req.Data2), s.now())
	reply(w, map[string]bool{"ok": true})
}

func songFailed(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, errNoSong):
		fail(w, http.StatusNotFound, "no such song")
	default:
		fail(w, http.StatusInternalServerError, err.Error())
	}
	return true
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "bad request: "+err.Error())
		return false
	}
	return true
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func pathEscape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// page serves the built page. A path with a file extension is a file; any
// other path gets index.html.
func page(files fs.FS) http.Handler {
	static := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// File names are fixed, not hashed, so a rebuild must not be cached.
		w.Header().Set("Cache-Control", "no-cache")
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if path.Ext(name) != "" && name != "index.html" {
			static.ServeHTTP(w, r)
			return
		}
		index, err := fs.ReadFile(files, "index.html")
		if err != nil {
			http.Error(w, "the page is not built: run build.sh (or npm run build in web/)", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(index)
	})
}
