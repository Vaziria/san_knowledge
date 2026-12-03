package x

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The page tests run x.js, reposts.js and post.js against pages of X's two
// web clients, saved in testdata/dom from probes of a signed-in browser
// (the structure and attributes are X's; names, texts and ids are made up):
// the old one with its data-testid attributes, and the new one of
// 2026-12-03, which dropped them. Each page is served on loopback and
// opened in a headless Chrome of its own (a fresh profile, never the
// user's), which runs the helpers and writes what they return into the
// page for --dump-dom. Without Chrome they are skipped; SAN_REMOTE_CHROME
// names it when it is not where Chrome installs itself.

// chromePath finds a Chrome or Chromium to run headless.
func chromePath() string {
	if p := os.Getenv("SAN_REMOTE_CHROME"); p != "" {
		return p
	}
	for _, name := range []string{"chrome", "google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	var places []string
	switch runtime.GOOS {
	case "windows":
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
			if d := os.Getenv(env); d != "" {
				places = append(places, filepath.Join(d, "Google", "Chrome", "Application", "chrome.exe"))
			}
		}
	case "darwin":
		places = append(places, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome")
	}
	for _, p := range places {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

var pageOut = regexp.MustCompile(`(?s)<pre id="__out">(.*?)</pre>`)

// runPage serves the fixtures as one page at path, with x.js and code (the
// body of an async function, with __sanX ready) after them, and returns
// what code returned, as JSON. Links do not navigate: the page stays.
func runPage(t *testing.T, chrome, path string, fixtures []string, code string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("<!doctype html><html lang=\"en\"><head><meta charset=\"utf-8\"><style>body{margin:0}</style></head><body>\n")
	for _, f := range fixtures {
		raw, err := os.ReadFile(filepath.Join("testdata", "dom", f))
		if err != nil {
			t.Fatal(err)
		}
		b.Write(raw)
		b.WriteString("\n")
	}
	b.WriteString("<pre id=\"__out\"></pre>\n<script>\n" + xJS + "\n</script>\n<script>\n")
	b.WriteString("document.addEventListener('click', (e) => { if (e.target.closest?.('a')) e.preventDefault(); }, true);\n")
	b.WriteString("(async () => {\n  let out;\n  try {\n    out = await (async () => {\n" + code + "\n})();\n  } catch (e) {\n    out = { error: String(e?.stack ?? e) };\n  }\n  document.getElementById('__out').textContent = JSON.stringify(out);\n})();\n</script>\n</body></html>\n")
	page := b.String()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, page)
	}))
	defer srv.Close()
	profile, err := os.MkdirTemp("", "san_remote-x-chrome-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(profile)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, chrome, "--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
		"--disable-extensions", "--user-data-dir="+profile, "--window-size=1280,2000", "--virtual-time-budget=10000",
		"--dump-dom", srv.URL+path).Output()
	if err != nil {
		t.Fatalf("chrome: %v", err)
	}
	m := pageOut.FindSubmatch(out)
	if m == nil || len(m[1]) == 0 {
		t.Fatalf("the page wrote nothing; it is:\n%.2000s", out)
	}
	got := html.UnescapeString(string(m[1]))
	if strings.HasPrefix(got, `{"error":`) {
		t.Fatalf("the page failed: %s", got)
	}
	return got
}

// sameJSON fails t when got and want, both JSON, are not the same value.
func sameJSON(t *testing.T, what, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("%s: %v in %s", what, err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("%s: the test's own JSON: %v", what, err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s:\n got %s\nwant %s", what, got, want)
	}
}

// idTime is the time in an X id, as the page writes it (toISOString).
func idTime(id string) string {
	n, _ := strconv.ParseUint(id, 10, 64)
	return time.UnixMilli(int64(n>>22) + 1288834974657).UTC().Format("2006-01-02T15:04:05.000Z")
}

func msTime(ms int64) string {
	return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05.000Z")
}

// The page's own JavaScript (reposts.js, post.js) is an async function
// body; inline runs it as one.
func inline(body string) string { return "await (async () => {\n" + body + "\n})()" }

func TestPages(t *testing.T) {
	chrome := chromePath()
	if chrome == "" {
		t.Skip("no Chrome to run the pages in; set SAN_REMOTE_CHROME")
	}
	const gone = "Hmm...this page doesn\u2019t exist. Try searching for something else.\nSearch"
	cases := []struct {
		name, path string
		fixtures   []string
		code, want string
		check      func(t *testing.T, got string)
	}{{
		name: "new home", path: "/home", fixtures: []string{"home_new.html"},
		code: `const S = __sanX, st = S.state();
return { signedIn: st.signedIn, signedOut: st.signedOut, lang: st.lang, composer: st.composer, account: S.account(), openComposer: S.openComposer(), posts: S.posts('orang_lain').map((p) => p.link) };`,
		want: `{"signedIn":true,"signedOut":false,"lang":"en","composer":false,"account":{"name":"Akun Contoh","handle":"contoh_akun"},"openComposer":true,"posts":["/orang_lain/status/2128441310856282490"]}`,
	}, {
		name: "new composer", path: "/compose/post", fixtures: []string{"compose_new.html"},
		code: `const S = __sanX, st = S.state();
const pasted = S.paste(0, 'TES san_remote - akan dihapus');
return { composer: st.composer, posts: st.posts, submit: st.submit, enabled: st.enabled, line: st.line, pasted, text0: S.text(0), text1: S.text(1),
  media: [S.media(0), S.media(1)], canAdd: S.canAddPost(), add: S.addPost(), schedule: await S.openSchedule(), drafts: S.openDrafts(), close: S.close() };`,
		want: `{"composer":true,"posts":2,"submit":"Schedule","enabled":true,"line":"Will send on Thu, Dec 10, 2026 at 9:07 AM","pasted":true,
  "text0":"TES san_remote - akan dihapus","text1":"kedua","media":[0,1],"canAdd":true,"add":true,"schedule":true,"drafts":true,"close":true}`,
	}, {
		name: "new schedule dialog", path: "/compose/post", fixtures: []string{"schedule_new.html"},
		code: `const S = __sanX, st = S.state();
const before = S.when().line;
const w = await S.setWhen(2027, 1, 15, 9, 7, 'am');
return { schedule: st.schedule, composer: st.composer, before, w, turned: window.__turned ?? 0, confirm: S.confirmSchedule() };`,
		want: `{"schedule":true,"composer":true,"before":"Will send on Thu, Dec 3, 2026 at 9:32 PM",
  "w":{"year":"2027","month":"1","day":"15","hour":"9","minute":"07","ampm":"am","line":"Will send on Fri, Jan 15, 2027 at 9:07 AM"},"turned":1,"confirm":true}`,
	}, {
		name: "new discard question", path: "/compose/post", fixtures: []string{"discard_new.html"},
		code: `const S = __sanX, st = S.state();
const discard = S.discard();
return { composer: st.composer, schedule: st.schedule, sheet: st.sheet, submit: st.submit, enabled: st.enabled, line: st.line, discard, pressed: window.__pressed, sheetText: S.sheetText().split('\n')[0] };`,
		want: `{"composer":true,"schedule":false,"sheet":true,"submit":"Schedule","enabled":false,"line":"Will send on Thu, Dec 10, 2026 at 9:00 AM","discard":true,"pressed":"discard","sheetText":"Discard post?"}`,
	}, {
		name: "new Scheduled tab", path: "/compose/post/unsent/scheduled", fixtures: []string{"scheduled_new.html"},
		code: `const S = __sanX;
return { loaded: S.listLoaded(), rows: S.scheduled(), edit: S.openEdit(), editing: S.editing(), open: S.openScheduled(1) };`,
		want: `{"loaded":true,"rows":[{"line":"Will send on Fri, Dec 4, 2026 at 12:20 PM","text":"Post pertama yang terjadwal.","more":""},
  {"line":"Will send on Sat, Dec 5, 2026 at 9:07 AM","text":"Utas kedua.","more":"1 more post"}],"edit":true,"editing":false,"open":true}`,
	}, {
		name: "new Scheduled tab in Edit", path: "/compose/post/unsent/scheduled", fixtures: []string{"scheduled_edit_new.html"},
		code: `const S = __sanX;
return { lines: S.scheduled().map((r) => r.line), editing: S.editing(), selected: S.selected(), del: S.deleteSelected() };`,
		want: `{"lines":["Will send on Fri, Dec 4, 2026 at 12:20 PM","Will send on Sat, Dec 5, 2026 at 9:07 AM"],"editing":true,"selected":[false,true],"del":true}`,
	}, {
		name: "new profile", path: "/contoh_akun", fixtures: []string{"profile_new.html"},
		code: `const S = __sanX;
return { loaded: S.profileLoaded(), posts: S.posts('contoh_akun'), tab: S.repostsTab('contoh_akun'), has: S.hasPost('/contoh_akun/status/2127996180131152230'),
  menuOpen: S.postMenu('/contoh_akun/status/2128358567753159114'), menu: S.menu(), timeline: S.timelineLoaded() };`,
		want: fmt.Sprintf(`{"loaded":true,"posts":[
  {"text":"Post terbaru dengan tautan contoh.example/v/abc","at":%q,"link":"/contoh_akun/status/2128358567753159114"},
  {"text":"Post kemarin, dengan video.","at":%q,"link":"/contoh_akun/status/2127996180131152230"}],
  "tab":{"state":""},"has":true,"menuOpen":true,"menu":["Delete","Pin to your profile"],"timeline":true}`, idTime("2128358567753159114"), idTime("2127996180131152230")),
	}, {
		name: "new Reposts tab", path: "/contoh_akun/reposts", fixtures: []string{"relay_store.html", "reposts_new.html"},
		code: `const S = __sanX;
const rows = ` + inline(repostsJS) + `;
return { tab: S.repostsTab('contoh_akun'), own: S.posts('contoh_akun'), rows };`,
		check: func(t *testing.T, got string) {
			var r struct {
				Tab  tabState
				Own  []listed
				Rows []repostRow
			}
			if err := json.Unmarshal([]byte(got), &r); err != nil {
				t.Fatal(err)
			}
			if r.Tab.State != "posts" || len(r.Own) != 0 || len(r.Rows) != 3 {
				t.Fatalf("tab %+v, own %v, %d rows: %s", r.Tab, r.Own, len(r.Rows), got)
			}
			want := repostRow{Context: "You reposted", By: "/contoh_akun", App: true, Reposter: "contoh_akun", RepostedAt: msTime(1796290152000),
				ID: "2127948018838343889", Handle: "orang_lain", Name: "Orang Lain", Text: "Teks asli #tes https://contoh.example/a ",
				Created: msTime(1796177317000), Media: []string{"video"}, Href: "/orang_lain/status/2127948018838343889",
				User: []string{"Orang Lain", "@orang_lain"}, Shown: "Teks asli #tes https://contoh.example/a", DrawnMedia: true}
			if !reflect.DeepEqual(r.Rows[0], want) {
				t.Errorf("the repost in X's store:\n got %+v\nwant %+v", r.Rows[0], want)
			}
			if !r.Rows[1].Promoted || r.Rows[1].Context != "" {
				t.Errorf("the ad: %+v", r.Rows[1])
			}
			page := repostRow{Context: "You reposted", By: "/contoh_akun", Media: []string{}, Href: "/pihak_ketiga/status/2127711447270764782",
				User: []string{"Pihak Ketiga", "@pihak_ketiga"}, Shown: "Only on the page", DrawnMedia: true}
			if !reflect.DeepEqual(r.Rows[2], page) {
				t.Errorf("the repost on the page alone:\n got %+v\nwant %+v", r.Rows[2], page)
			}
			var ids []string
			for _, p := range reposted(r.Rows, "contoh_akun", true) {
				ids = append(ids, p.ID+" "+p.Text)
			}
			if strings.Join(ids, "|") != "2127948018838343889 Teks asli #tes https://contoh.example/a|2127711447270764782 Only on the page" {
				t.Errorf("reposted: %q", ids)
			}
		},
	}, {
		name: "new post page", path: "/orang_lain/status/2127948018838343889", fixtures: []string{"relay_store.html", "post_new.html"},
		code: `const S = __sanX;
const ps = S.postState('2127948018838343889'), reply = S.postState('2128171782842810706');
const open = S.openUnrepost('2127948018838343889'), offered = S.undoOffered(), undo = S.confirmUnrepost(), notOpen = S.openUnrepost('2128171782842810706');
const post = ` + inline(`const ID = "2127948018838343889";`+"\n"+postJS) + `;
return { ps, reply, open, offered, undo, notOpen, pressed: window.__pressed, post };`,
		want: fmt.Sprintf(`{"ps":{"found":true,"link":"/orang_lain/status/2127948018838343889","reposted":true,"repost":false},
  "reply":{"found":true,"link":"/penjawab/status/2128171782842810706","reposted":false,"repost":true},
  "open":true,"offered":true,"undo":true,"notOpen":false,"pressed":["repost","undo"],
  "post":{"id":"2127948018838343889","author":"Orang Lain","handle":"orang_lain","created":%q,"caption":"Teks asli #tes https://contoh.example/a",
    "tags":["tes"],"media":[{"type":"video","url":"https://video.example/best.mp4","alt":""}],"article":null}}`, msTime(1796177317000)),
	}, {
		name: "new page not there", path: "/i/status/2", fixtures: []string{"gone_new.html"},
		code: `const S = __sanX;
const post = ` + inline(`const ID = "2";`+"\n"+postJS) + `;
return { ps: S.postState('2'), post, tab: S.repostsTab('nobody'), loaded: S.profileLoaded() };`,
		want: fmt.Sprintf(`{"ps":{"found":false,"gone":%[1]q},"post":{"gone":%[1]q},"tab":{"state":"gone","text":%[1]q},"loaded":true}`, gone),
	}, {
		name: "old client", path: "/home", fixtures: []string{"old.html"},
		code: `const S = __sanX, st = S.state();
return { signedIn: st.signedIn, composer: st.composer, posts: st.posts, submit: st.submit, enabled: st.enabled, account: S.account(), text0: S.text(0),
  media: [S.media(0), S.media(1)], canAdd: S.canAddPost(), open: S.openComposer(), schedule: await S.openSchedule(), profile: S.openProfile(),
  list: S.posts('contoh_akun'), reposts: S.posts('orang_lain'), ps: S.postState('2127948018838343889'), ps2: S.postState('2128358567753159114'),
  menu: S.postMenu('/contoh_akun/status/2128358567753159114'), close: S.close() };`,
		want: `{"signedIn":true,"composer":true,"posts":2,"submit":"Post all","enabled":false,"account":{"name":"Akun Contoh","handle":"contoh_akun"},"text0":"Halo",
  "media":[2,0],"canAdd":true,"open":true,"schedule":true,"profile":true,
  "list":[{"text":"Post sendiri","at":"2026-12-03T05:20:00.000Z","link":"/contoh_akun/status/2128358567753159114"}],"reposts":[],
  "ps":{"found":true,"link":"/orang_lain/status/2127948018838343889","reposted":true,"repost":false},
  "ps2":{"found":true,"link":"/contoh_akun/status/2128358567753159114","reposted":false,"repost":true},"menu":true,"close":true}`,
	}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := runPage(t, chrome, c.path, c.fixtures, c.code)
			if c.check != nil {
				c.check(t, got)
				return
			}
			sameJSON(t, c.name, got, c.want)
		})
	}
}
