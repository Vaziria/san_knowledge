// Package server is San Piano's web app: it listens to the piano, records
// takes against the page's metronome, writes them as a score while they are
// played, and keeps the saved songs in a folder, each as the take (.json), a
// MIDI file (.mid) and a MusicXML score (.musicxml).
//
//	srv, err := server.New(server.Config{Dir: "D:/music/san_piano"})
//	go srv.Run(ctx) // finds the piano, and finds it again after a replug
//	http.ListenAndServe("127.0.0.1:7490", srv.Handler())
//
// The page talks to it with JSON under /api and gets what is played as
// server-sent events from /api/events.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	san_piano "github.com/wargasipil/san_piano"
	"github.com/wargasipil/san_piano/score"
)

// Config sets up a Server.
type Config struct {
	// Dir is the folder songs are saved in. It is created when missing.
	Dir string
	// Device picks the MIDI input by number or part of its name; empty
	// takes the first one.
	Device string
	// TestInput adds POST /api/test/midi, which plays a MIDI message as if
	// it came from the piano, for testing without one.
	TestInput bool
	// Logf logs what the server does; nil logs nothing.
	Logf func(format string, args ...any)
}

// Server records takes and keeps songs. Its methods are safe for concurrent
// use.
type Server struct {
	cfg   Config
	files fs.FS
	now   func() time.Time

	mu        sync.Mutex
	device    string // name of the open MIDI input, "" when none
	deviceErr string // why there is none
	rec       *recording
	last      *score.Take // stopped and not saved yet
	subs      map[chan message]struct{}

	songsMu sync.Mutex // the files in cfg.Dir
}

type recording struct {
	take    score.Take
	start   time.Time   // the count-in's first click
	pending *time.Timer // a score update on its way
}

// message is a server-sent event.
type message struct {
	event string
	data  []byte
}

// unsavedFile keeps the last take that was stopped but not saved, so a
// restart does not lose it.
const unsavedFile = ".unsaved.json"

// New makes a Server for cfg, creating its folder.
func New(cfg Config) (*Server, error) {
	if cfg.Dir == "" {
		return nil, errors.New("server: no folder for the songs")
	}
	if err := os.MkdirAll(cfg.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("server: songs folder: %w", err)
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	s := &Server{cfg: cfg, files: Dist(), now: time.Now, subs: map[chan message]struct{}{}}
	if data, err := os.ReadFile(filepath.Join(cfg.Dir, unsavedFile)); err == nil {
		var t score.Take
		if json.Unmarshal(data, &t) == nil && t.Settings.Check() == nil {
			s.last = &t
		}
	}
	return s, nil
}

// Run keeps the piano open until ctx ends: it looks for it every two seconds
// while there is none, and looks again when it is unplugged.
func (s *Server) Run(ctx context.Context) {
	for ctx.Err() == nil {
		d, err := san_piano.Find(s.cfg.Device)
		var in *san_piano.Input
		if err == nil {
			in, err = san_piano.Open(d.ID)
		}
		if err != nil {
			s.setDevice("", deviceError(err))
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
			}
			continue
		}
		s.cfg.Logf("listening to %s (input %d)", d.Name, d.ID)
		s.setDevice(d.Name, "")
		s.listen(ctx, in)
		if ctx.Err() == nil {
			s.cfg.Logf("%s is gone", d.Name)
			s.setDevice("", "The piano was disconnected: plug it in again.")
		}
	}
}

// listen feeds what in sends until it closes, ctx ends, or its device leaves
// the list (unplugged).
func (s *Server) listen(ctx context.Context, in *san_piano.Input) {
	opened := s.now()
	check := time.NewTicker(2 * time.Second)
	defer check.Stop()
	defer in.Close()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-in.Events():
			if !ok {
				return
			}
			s.Feed(ev, opened.Add(ev.Time))
		case <-check.C:
			list, err := san_piano.Devices()
			found := false
			for _, d := range list {
				found = found || d.Name == in.Device.Name
			}
			if err != nil || !found {
				return
			}
		}
	}
}

func deviceError(err error) string {
	if errors.Is(err, san_piano.ErrNoDevice) {
		return "No piano found: plug it in and switch it on."
	}
	return err.Error()
}

func (s *Server) setDevice(name, problem string) {
	s.mu.Lock()
	changed := s.device != name || s.deviceErr != problem
	s.device, s.deviceErr = name, problem
	s.mu.Unlock()
	if changed {
		s.broadcast("device", map[string]string{"name": name, "error": problem})
	}
}

// Feed takes one message from the piano, which arrived at the given time.
// Every key and the sustain pedal go to the page at once; while a take is
// being recorded they are added to it too.
func (s *Server) Feed(ev san_piano.Event, at time.Time) {
	var e score.Event
	switch {
	case ev.Kind == san_piano.NoteOn:
		e = score.Event{Type: score.On, Note: int(ev.Note), Vel: int(ev.Velocity)}
	case ev.Kind == san_piano.NoteOff:
		e = score.Event{Type: score.Off, Note: int(ev.Note)}
	case ev.Kind == san_piano.ControlChange && ev.Controller == san_piano.SustainPedal:
		e = score.Event{Type: score.Pedal, Value: ev.Value}
	default:
		return
	}
	s.mu.Lock()
	if r := s.rec; r != nil {
		e.T = math.Round(at.Sub(r.start).Seconds()*1000) / 1000
		r.take.Events = append(r.take.Events, e)
		if r.pending == nil && e.Type != score.Pedal {
			r.pending = time.AfterFunc(150*time.Millisecond, s.pushScore)
		}
	}
	s.mu.Unlock()
	s.broadcast("midi", e)
}

// pushScore sends the page the take being recorded, written as it stands.
func (s *Server) pushScore() {
	s.mu.Lock()
	r := s.rec
	if r == nil {
		s.mu.Unlock()
		return
	}
	r.pending = nil
	t := r.take
	t.Events = append([]score.Event(nil), r.take.Events...)
	until := s.now().Sub(r.start).Seconds()
	s.mu.Unlock()
	s.broadcast("score", render(t, until, "New take"))
}

// View is a take written out, for the page.
type View struct {
	MusicXML string  `json:"musicxml"`
	Start    float64 `json:"start"`   // where measure 1 begins in the take, in seconds
	Key      string  `json:"key"`     // "A minor"
	Fifths   int     `json:"fifths"`  // the key signature
	Guessed  bool    `json:"guessed"` // the key was guessed from the notes
	Measures int     `json:"measures"`
	Notes    int     `json:"notes"`
	// Written is every note as the score writes it: what the page edits,
	// draws as not angka and plays when the notes were edited.
	Written []score.Written `json:"written"`
	// Edited says the notes were changed by hand.
	Edited bool `json:"edited"`
}

func render(t score.Take, until float64, title string) View {
	sc := score.Build(t, until)
	written := sc.Written
	if written == nil {
		written = []score.Written{}
	}
	return View{
		MusicXML: string(sc.MusicXML(title)),
		Start:    sc.Start,
		Key:      sc.Key.Name(),
		Fifths:   sc.Key.Fifths,
		Guessed:  sc.Guessed,
		Measures: len(sc.Measures),
		Notes:    sc.Notes,
		Written:  written,
		Edited:   sc.Edited,
	}
}

// subscribe and unsubscribe add and remove a page listening to /api/events.
func (s *Server) subscribe(ch chan message) {
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
}

func (s *Server) unsubscribe(ch chan message) {
	s.mu.Lock()
	delete(s.subs, ch)
	s.mu.Unlock()
}

// broadcast sends an event to every page. A page that has fallen far behind
// misses it rather than holding the others up.
func (s *Server) broadcast(event string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.subs {
		select {
		case ch <- message{event, data}:
		default:
		}
	}
}
