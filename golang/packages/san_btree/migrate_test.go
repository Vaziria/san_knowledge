package san_btree

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Value types before and after a change.

type kwV1 struct {
	Name     string
	Interest int64
	Tags     []string
	Old      int32 // dropped in kwV2
}

type kwV2 struct { // fields reordered, Old gone, Score and Note added
	Score    float64
	Tags     []string
	Name     string
	Note     *string
	Interest int64
}

func setMigrateBatch(t *testing.T, n int) {
	old := migrateBatch
	migrateBatch = n
	t.Cleanup(func() { migrateBatch = old })
}

// onlyIndexFiles fails when the folder holds anything but kw.index and
// kw_<n>.data (no ~new files, no marker).
func onlyIndexFiles(t *testing.T, dir string) {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`^kw(\.index|_\d+\.data)$`)
	var bad []string
	for _, e := range ents {
		if !re.MatchString(e.Name()) {
			bad = append(bad, e.Name())
		}
	}
	if len(bad) > 0 {
		t.Fatalf("left over in %s: %v", dir, bad)
	}
}

func kwV1Value(i int) kwV1 {
	v := kwV1{Name: fmt.Sprintf("keyword %d %s", i, strings.Repeat("x", i%40)), Interest: int64(i * 3), Old: int32(i)}
	switch i % 3 {
	case 0: // nil Tags
	case 1:
		v.Tags = []string{}
	default:
		v.Tags = []string{"a", strconv.Itoa(i)}
	}
	return v
}

func kwV2From(v kwV1) kwV2 { return kwV2{Name: v.Name, Interest: v.Interest, Tags: v.Tags} }

// fillV1 makes an index of kwV1 with n keys, some updated and deleted (so
// there is garbage, compacted data files and tombstones), and returns its
// contents.
func fillV1(t *testing.T, base string, n int, opts ...Option) map[string]kwV1 {
	t.Helper()
	ix := mustOpen[string, kwV1](t, base, opts...)
	defer ix.Close()
	if err := ix.Batch(func(b *Batch[string, kwV1]) error {
		for i := range n {
			b.Put(fmt.Sprintf("k%05d", i), kwV1Value(i))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i += 7 {
		if err := ix.Put(fmt.Sprintf("k%05d", i), kwV1Value(i+1)); err != nil {
			t.Fatal(err)
		}
	}
	for i := 3; i < n; i += 11 {
		if _, err := ix.Delete(fmt.Sprintf("k%05d", i)); err != nil {
			t.Fatal(err)
		}
	}
	return dump(t, ix)
}

func sameDeep[K comparable, V any](t *testing.T, got, want map[K]V, what string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d keys, want %d", what, len(got), len(want))
	}
	for k, w := range want {
		g, ok := got[k]
		if !ok || !reflect.DeepEqual(g, w) {
			t.Fatalf("%s: key %v = %#v (found %v), want %#v", what, k, g, ok, w)
		}
	}
}

func TestMigrateByName(t *testing.T) {
	setMigrateBatch(t, 500) // several commits
	base := tempBase(t)
	old := fillV1(t, base, 3000, ChunkSize(4<<10), DataFileSize(64<<10), withNoSync())
	want := map[string]kwV2{}
	for k, v := range old {
		want[k] = kwV2From(v)
	}

	if err := Migrate(base, ByName[string, kwV1, kwV2], withNoSync()); err != nil {
		t.Fatal(err)
	}
	onlyIndexFiles(t, filepath.Dir(base))
	ix := mustOpen[string, kwV2](t, base, withNoSync())
	sameDeep(t, dump(t, ix), want, "migrated")
	checkTree(t, ix.c)
	if ix.c.cfg.chunkSize != 4<<10 || ix.c.cfg.dataLimit != 64<<10 {
		t.Fatalf("options not kept: chunk %d, data file %d", ix.c.cfg.chunkSize, ix.c.cfg.dataLimit)
	}
	if len(ix.Stats().DataFiles) < 2 {
		t.Fatal("expected the copy to fill more than one 64 KB data file")
	}
	// The new index takes writes, and the old type is refused now.
	note := "n"
	if err := ix.Put("new", kwV2{Name: "new", Note: &note}); err != nil {
		t.Fatal(err)
	}
	ix.Close()
	if _, err := NewIndex[string, kwV1](base); !errors.Is(err, ErrTypeMismatch) {
		t.Fatalf("old type after migrate: %v", err)
	}
	ix = mustOpen[string, kwV2](t, base, withNoSync())
	if v, ok, err := ix.Get("new"); err != nil || !ok || *v.Note != "n" {
		t.Fatalf("Get after reopen: %v %v %v", v, ok, err)
	}
	ix.Close()
}

func TestMigrateOwnFnAndSkip(t *testing.T) {
	type v1 struct {
		Count int32
		Label string
	}
	type v2 struct {
		Count string // another kind: ByName refuses it
		Label string
	}
	base := tempBase(t)
	ix := mustOpen[int, v1](t, base, withNoSync())
	for i := range 200 {
		ix.Put(i, v1{Count: int32(i * 10), Label: "l" + strconv.Itoa(i)})
	}
	ix.Close()

	err := Migrate(base, ByName[int, v1, v2], withNoSync())
	if err == nil || !strings.Contains(err.Error(), "v2.Count is int32 in Old and string in New") {
		t.Fatalf("ByName on a changed kind: %v", err)
	}
	onlyIndexFiles(t, filepath.Dir(base))
	ix = mustOpen[int, v1](t, base, withNoSync())
	if ix.Len() != 200 {
		t.Fatalf("old index changed: %d keys", ix.Len())
	}
	ix.Close()

	err = Migrate(base, func(k int, o v1) (v2, error) {
		if k%2 == 1 {
			return v2{}, ErrSkip
		}
		return v2{Count: strconv.Itoa(int(o.Count)), Label: o.Label}, nil
	}, withNoSync())
	if err != nil {
		t.Fatal(err)
	}
	onlyIndexFiles(t, filepath.Dir(base))
	nx := mustOpen[int, v2](t, base, withNoSync())
	defer nx.Close()
	got := dump(t, nx)
	if len(got) != 100 {
		t.Fatalf("%d keys, want 100 (odd ones skipped)", len(got))
	}
	for k, v := range got {
		if k%2 == 1 || v.Count != strconv.Itoa(k*10) || v.Label != "l"+strconv.Itoa(k) {
			t.Fatalf("key %d: %#v", k, v)
		}
	}
	checkTree(t, nx.c)
}

func TestMigrateRefusals(t *testing.T) {
	// Nothing there: an error, and nothing created.
	dir := t.TempDir()
	base := filepath.Join(dir, "kw")
	if err := Migrate(base, ByName[string, kwV1, kwV2]); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing index: %v", err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Fatalf("files made for a missing index: %v", ents)
	}

	want := fillV1(t, base, 300, withNoSync())
	unchanged := func(what string) {
		t.Helper()
		onlyIndexFiles(t, dir)
		ix := mustOpen[string, kwV1](t, base, withNoSync())
		sameDeep(t, dump(t, ix), want, what)
		ix.Close()
	}

	type wrong struct{ Name string }
	if err := Migrate(base, ByName[string, wrong, kwV2], withNoSync()); !errors.Is(err, ErrTypeMismatch) {
		t.Fatalf("wrong Old: %v", err)
	}
	unchanged("after a wrong Old")

	if err := Migrate[string, kwV1, kwV2](base, nil); !errors.Is(err, ErrBadOption) {
		t.Fatalf("nil fn: %v", err)
	}

	type withMap struct{ M map[string]int }
	if err := Migrate(base, func(string, kwV1) (withMap, error) { return withMap{}, nil }, withNoSync()); !errors.Is(err, ErrBadValueType) {
		t.Fatalf("New with a map: %v", err)
	}
	unchanged("after a refused New")

	boom := errors.New("boom")
	calls := 0
	err := Migrate(base, func(k string, v kwV1) (kwV2, error) {
		if calls++; calls == 150 {
			return kwV2{}, boom
		}
		return kwV2From(v), nil
	}, withNoSync())
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "key k") {
		t.Fatalf("fn error: %v", err)
	}
	unchanged("after an fn error")

	ix := mustOpen[string, kwV1](t, base, withNoSync())
	if err := Migrate(base, ByName[string, kwV1, kwV2], withNoSync()); !errors.Is(err, ErrInUse) {
		t.Fatalf("open index: %v", err)
	}
	ix.Close()
	unchanged("after ErrInUse")
}

func TestMigrateOptions(t *testing.T) {
	base := tempBase(t)
	want := fillV1(t, base, 500, ChunkSize(4<<10), withNoSync())
	if err := Migrate(base, ByName[string, kwV1, kwV1], ChunkSize(8<<10), DataFileSize(128<<10), withNoSync()); err != nil {
		t.Fatal(err)
	}
	ix := mustOpen[string, kwV1](t, base, withNoSync())
	defer ix.Close()
	if ix.c.cfg.chunkSize != 8<<10 || ix.c.cfg.dataLimit != 128<<10 {
		t.Fatalf("options: chunk %d, data file %d", ix.c.cfg.chunkSize, ix.c.cfg.dataLimit)
	}
	sameDeep(t, dump(t, ix), want, "same type, new options")
	if st := ix.Stats(); len(st.DataFiles) != 1 || st.DataFiles[0].Garbage != 0 {
		t.Fatalf("a migrated index has no garbage: %+v", st.DataFiles)
	}
	checkTree(t, ix.c)
}

// url.URL and url.Userinfo as an older Go may have had them: no OmitHost
// and RawFragment, fields in another order. A Go upgrade that changes
// url.URL makes an index holding *url.URL refuse to open; Migrate with a
// copy of the old struct and ByName brings it over.
type userinfoOld struct {
	username    string
	password    string
	passwordSet bool
}

type urlOld struct {
	Scheme     string
	Opaque     string
	User       *userinfoOld
	Host       string
	Path       string
	RawPath    string
	ForceQuery bool
	RawQuery   string
	Fragment   string
}

type resourceOld struct {
	ID        string
	Link      string
	EmbedLink *urlOld
	Tags      []string
	Title     string
	LocalPath string
}

type resourceNew struct {
	ID           string
	Link         string
	EmbedLink    *url.URL
	Tags         []string
	Title        string
	LocalPath    string
	MovieMovLink string // added
}

func TestMigrateResourceURL(t *testing.T) {
	base := tempBase(t)
	ix := mustOpen[int, *resourceOld](t, base, withNoSync())
	old := map[int]*resourceOld{
		1: {ID: "a1", Link: "https://avtub.example/1", Tags: []string{"hd"}, Title: "One",
			EmbedLink: &urlOld{Scheme: "https", User: &userinfoOld{"user", "p@ss", true},
				Host: "cdn.example.com:8443", Path: "/e/abc", RawQuery: "x=1", Fragment: "frag"}},
		2: {ID: "a2"},
		3: {ID: "a3", Tags: []string{}, EmbedLink: &urlOld{Scheme: "https", Host: "h"}},
		4: nil,
	}
	for k, v := range old {
		if err := ix.Put(k, v); err != nil {
			t.Fatal(err)
		}
	}
	ix.Close()
	if _, err := NewIndex[int, *resourceNew](base); !errors.Is(err, ErrTypeMismatch) {
		t.Fatalf("new type before migrate: %v", err)
	}

	if err := Migrate(base, ByName[int, *resourceOld, *resourceNew], withNoSync()); err != nil {
		t.Fatal(err)
	}
	nx := mustOpen[int, *resourceNew](t, base, withNoSync())
	defer nx.Close()
	got := dump(t, nx)
	if len(got) != 4 || got[4] != nil {
		t.Fatalf("got %d keys, key 4 = %v", len(got), got[4])
	}
	r := got[1]
	if r.ID != "a1" || r.Title != "One" || !reflect.DeepEqual(r.Tags, []string{"hd"}) || r.MovieMovLink != "" {
		t.Fatalf("key 1: %#v", r)
	}
	if s := r.EmbedLink.String(); s != "https://user:p%40ss@cdn.example.com:8443/e/abc?x=1#frag" {
		t.Fatalf("url %s", s)
	}
	if p, ok := r.EmbedLink.User.Password(); !ok || p != "p@ss" || r.EmbedLink.User.Username() != "user" {
		t.Fatalf("user info %v", r.EmbedLink.User)
	}
	if got[2].EmbedLink != nil || got[2].Tags != nil {
		t.Fatalf("key 2: nil fields came back as %#v", got[2])
	}
	if got[3].Tags == nil || len(got[3].Tags) != 0 || got[3].EmbedLink.User != nil || got[3].EmbedLink.Host != "h" {
		t.Fatalf("key 3: %#v", got[3])
	}
}

func TestByNameRules(t *testing.T) {
	type status int32
	type pA struct{ X, Y int16 }
	type pB struct{ Y, X int16 }
	type a struct {
		S    status
		Arr  [2]pA
		PP   **pA
		List []pA
		Nil  []pA
		Gone string
		Same []string
	}
	type b struct {
		Same []string
		List []pB
		Nil  []pB
		PP   **pB
		Arr  [2]pB
		S    int32
		New  string
	}
	p := &pA{1, 2}
	in := a{S: 7, Arr: [2]pA{{1, 2}, {3, 4}}, PP: &p, List: []pA{{5, 6}}, Gone: "x", Same: []string{"s"}}
	out, err := ByName[int, a, b](0, in)
	if err != nil {
		t.Fatal(err)
	}
	if out.S != 7 || out.Arr != [2]pB{{Y: 2, X: 1}, {Y: 4, X: 3}} || (**out.PP != pB{Y: 2, X: 1}) ||
		!reflect.DeepEqual(out.List, []pB{{Y: 6, X: 5}}) || out.Nil != nil || out.New != "" || out.Same[0] != "s" {
		t.Fatalf("got %#v", out)
	}
	p.X = 100 // the new value has its own objects
	if (**out.PP).X != 1 {
		t.Fatal("pointer shared with the old value")
	}

	// Same type: a plain copy.
	if got, err := ByName[int, kwV1, kwV1](0, kwV1Value(5)); err != nil || !reflect.DeepEqual(got, kwV1Value(5)) {
		t.Fatalf("same type: %#v %v", got, err)
	}

	// Refused, naming the place.
	type n1 struct{ Inner struct{ N int32 } }
	type n2 struct{ Inner struct{ N int64 } }
	if _, err := ByName[int, n1, n2](0, n1{}); err == nil || !strings.Contains(err.Error(), ".Inner.N is int32 in Old and int64 in New") {
		t.Fatalf("int32 to int64: %v", err)
	}
	type l1 struct{ A [3]int }
	type l2 struct{ A [4]int }
	if _, err := ByName[int, l1, l2](0, l1{}); err == nil || !strings.Contains(err.Error(), "another length") {
		t.Fatalf("array length: %v", err)
	}
	type s1 struct{ P string }
	type s2 struct{ P *string }
	if _, err := ByName[int, s1, s2](0, s1{}); err == nil || !strings.Contains(err.Error(), ".P is string in Old and *string in New") {
		t.Fatalf("string to *string: %v", err)
	}
	if _, err := ByName[int, int32, string](0, 1); err == nil {
		t.Fatal("int32 to string: no error")
	}
}

// TestMigrateCrash fails each file step of a Migrate in turn (the steps of
// the new index, the marker, the renames and deletes). As an error, the
// cleanup runs; as a crash, every step from there on fails too, so the
// files stay as a crash would leave them. Up to the marker's rename the old
// index must be whole (and a second Migrate must work); after it, the next
// open must finish the swap.
func TestMigrateCrash(t *testing.T) {
	setMigrateBatch(t, 150)
	root := t.TempDir()
	src := filepath.Join(root, "src")
	opts := []Option{ChunkSize(4 << 10), DataFileSize(64 << 10), withNoSync()}
	before := fillV1(t, filepath.Join(src, "kw"), 1500, opts...)
	after := map[string]kwV2{}
	for k, v := range before {
		after[k] = kwV2From(v)
	}
	conv := ByName[string, kwV1, kwV2]

	counter := &stepFault{}
	dir := filepath.Join(root, "count")
	copyDir(t, src, dir)
	if err := Migrate(filepath.Join(dir, "kw"), conv, withNoSync(), withFault(counter.hook)); err != nil {
		t.Fatal(err)
	}
	steps := counter.steps
	marker := 0
	for i, s := range steps {
		if s == "rename kw.migrate" {
			marker = i + 1
		}
	}
	if marker == 0 || marker == len(steps) {
		t.Fatalf("no marker step in %v", steps)
	}
	if all := strings.Join(steps, ","); !strings.Contains(all, "rename kw_1.data") || !strings.Contains(all, "remove kw_") {
		t.Fatalf("want several new data files renamed and an old one removed: %v", steps)
	}
	t.Logf("%d steps, marker at %d: %s", len(steps), marker, strings.Join(steps, ", "))

	run := 0
	for n := 1; n <= len(steps); n++ {
		if testing.Short() && n < marker-3 && n%7 != 0 {
			continue // the copy's commits are alike: a sample of them
		}
		for _, crash := range []bool{false, true} {
			dir := filepath.Join(root, fmt.Sprintf("r%d", run))
			run++
			copyDir(t, src, dir)
			base := filepath.Join(dir, "kw")
			f := &stepFault{n: n}
			hook := func(op, path string) error {
				err := f.hook(op, path)
				if crash && f.count >= n {
					return errInjected
				}
				return err
			}
			err := Migrate(base, conv, withNoSync(), withFault(hook))
			what := fmt.Sprintf("step %d (%s, crash %v)", n, steps[n-1], crash)
			if !errors.Is(err, errInjected) {
				t.Fatalf("%s: Migrate returned %v", what, err)
			}
			if n <= marker {
				if !crash {
					onlyIndexFiles(t, dir) // the cleanup ran
				}
				if _, err := NewIndex[string, kwV2](base); !errors.Is(err, ErrTypeMismatch) {
					t.Fatalf("%s: opened as the new type: %v", what, err)
				}
				ix := mustOpen[string, kwV1](t, base, opts...)
				sameDeep(t, dump(t, ix), before, what+": old index")
				checkTree(t, ix.c)
				ix.Close()
				if err := Migrate(base, conv, withNoSync()); err != nil {
					t.Fatalf("%s: second Migrate: %v", what, err)
				}
			}
			ix, err := NewIndex[string, kwV2](base, withNoSync())
			if err != nil {
				t.Fatalf("%s: open after: %v", what, err)
			}
			sameDeep(t, dump(t, ix), after, what+": new index")
			checkTree(t, ix.c)
			if err := ix.Put("probe", kwV2{Name: "probe"}); err != nil {
				t.Fatalf("%s: write: %v", what, err)
			}
			ix.Close()
			onlyIndexFiles(t, dir)
		}
	}
}

func TestMigrateMarkerChecks(t *testing.T) {
	base := tempBase(t)
	fillV1(t, base, 50, withNoSync())
	marker := base + markerSuffix

	// A damaged marker: the open refuses, and nothing is touched.
	os.WriteFile(marker, []byte("san_btree migrate 1\ndata 0\ncrc 00000000\n"), 0o644)
	if _, err := NewIndex[string, kwV1](base); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("damaged marker: %v", err)
	}
	// A marker naming a data file that is nowhere.
	var o options
	if _, err := writeMarker(base, []uint32{0, 9}, &o); err != nil {
		t.Fatal(err)
	}
	if _, err := NewIndex[string, kwV1](base); !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "data file 9") {
		t.Fatalf("missing file: %v", err)
	}
	// A marker another process is swapping: ErrInUse.
	f, err := os.OpenFile(marker, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := lockFile(f); err != nil {
		t.Fatal(err)
	}
	if _, err := NewIndex[string, kwV1](base); !errors.Is(err, ErrInUse) {
		t.Fatalf("locked marker: %v", err)
	}
	unlockFile(f)
	f.Close()
	os.Remove(marker)
	ix := mustOpen[string, kwV1](t, base, withNoSync())
	if ix.Len() == 0 {
		t.Fatal("index lost")
	}
	ix.Close()
}
