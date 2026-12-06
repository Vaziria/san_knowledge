package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/wargasipil/san_piano/score"
)

// SongInfo is a saved song as the list shows it.
type SongInfo struct {
	// ID is the song's file name without its extension: the song is
	// <ID>.json, <ID>.mid and <ID>.musicxml in the folder.
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Created time.Time `json:"created"`
	BPM     float64   `json:"bpm"`
	Beats   int       `json:"beats"`
	Length  float64   `json:"length"` // seconds
	Notes   int       `json:"notes"`  // keys pressed
}

// Song is a saved song with its take and score.
type Song struct {
	SongInfo
	Take  score.Take `json:"take"`
	View  View       `json:"view"`
	Files []string   `json:"files"` // where its three files are
}

// The three files of a song, by kind.
var songFiles = []string{".json", ".mid", ".musicxml"}

var errNoSong = errors.New("no such song")

func info(id string, t score.Take) SongInfo {
	notes := 0
	for _, ev := range t.Events {
		if ev.Type == score.On {
			notes++
		}
	}
	return SongInfo{ID: id, Name: t.Name, Created: t.Created, BPM: t.Settings.BPM,
		Beats: t.Settings.Beats, Length: t.Length, Notes: notes}
}

// fileID turns a song's name into a file name Windows accepts: without
// <>:"/\|?* and control characters, not ending in a dot or space, not a
// device name such as CON, and at most 80 characters.
func fileID(name string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.TrimSpace(name) {
		if strings.ContainsRune(`<>:"/\|?*`, r) || unicode.IsControl(r) || unicode.IsSpace(r) {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	id := []rune(b.String())
	if len(id) > 80 {
		id = id[:80]
	}
	out := strings.TrimRight(string(id), ". ")
	if out == "" || out[0] == '.' {
		out = "Untitled" + out
	}
	switch strings.ToUpper(strings.SplitN(out, ".", 2)[0]) {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		out = "_" + out
	}
	return out
}

// validID reports whether id can only name a song file in the folder.
func validID(id string) bool {
	return id != "" && id == fileID(id) && !strings.ContainsAny(id, `/\`)
}

func (s *Server) path(id, ext string) string { return filepath.Join(s.cfg.Dir, id+ext) }

// freeID is name's file name, with " (2)", " (3)" and so on added when
// another song has it. A song may keep its own (keep).
func (s *Server) freeID(name, keep string) string {
	base := fileID(name)
	id := base
	for n := 2; ; n++ {
		if id == keep {
			return id
		}
		if _, err := os.Stat(s.path(id, ".json")); errors.Is(err, os.ErrNotExist) {
			return id
		}
		id = fmt.Sprintf("%s (%d)", base, n)
	}
}

// writeSong writes a song's three files under id, each through a temporary
// file so a crash never leaves half of one.
func (s *Server) writeSong(id string, t score.Take) (Song, error) {
	sc := score.Build(t, t.Length)
	data, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return Song{}, err
	}
	contents := map[string][]byte{".json": data, ".mid": sc.MIDI(t), ".musicxml": sc.MusicXML(t.Name)}
	for _, ext := range []string{".mid", ".musicxml", ".json"} {
		if err := writeFile(s.path(id, ext), contents[ext]); err != nil {
			return Song{}, err
		}
	}
	return s.song(id, t), nil
}

func (s *Server) song(id string, t score.Take) Song {
	files := make([]string, len(songFiles))
	for i, ext := range songFiles {
		files[i] = s.path(id, ext)
	}
	return Song{SongInfo: info(id, t), Take: t, View: render(t, t.Length, t.Name), Files: files}
}

func writeFile(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (s *Server) readSong(id string) (score.Take, error) {
	if !validID(id) {
		return score.Take{}, errNoSong
	}
	data, err := os.ReadFile(s.path(id, ".json"))
	if errors.Is(err, os.ErrNotExist) {
		return score.Take{}, errNoSong
	}
	if err != nil {
		return score.Take{}, err
	}
	var t score.Take
	if err := json.Unmarshal(data, &t); err != nil {
		return score.Take{}, fmt.Errorf("%s.json is not a San Piano take: %w", id, err)
	}
	if err := t.Settings.Check(); err != nil {
		return score.Take{}, fmt.Errorf("%s.json: %w", id, err)
	}
	return t, nil
}

// listSongs reads every song in the folder, newest first. Files that are not
// takes are left out.
func (s *Server) listSongs() ([]SongInfo, error) {
	entries, err := os.ReadDir(s.cfg.Dir)
	if err != nil {
		return nil, err
	}
	list := []SongInfo{}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || e.IsDir() || strings.HasPrefix(id, ".") {
			continue
		}
		if t, err := s.readSong(id); err == nil {
			list = append(list, info(id, t))
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Created.After(list[j].Created) })
	return list, nil
}

func (s *Server) deleteSong(id string) error {
	if _, err := s.readSong(id); err != nil {
		return err
	}
	for _, ext := range songFiles {
		if err := os.Remove(s.path(id, ext)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
