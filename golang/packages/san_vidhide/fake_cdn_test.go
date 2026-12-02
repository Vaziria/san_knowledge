package san_vidhide

import (
	"fmt"
	"net/http"
	"path"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// cdn serves a source's master and media playlists, keys and segments:
// hls4 on the page's host, hls3 and hls2 on theirs. Every request must
// have the player page as its Referer and its scheme://host as its
// Origin; hls2's must carry its token.
func (f *fake) cdn(w http.ResponseWriter, r *http.Request, source string) {
	f.mu.Lock()
	origin := r.Header.Get("Origin")
	if origin == "" || !strings.HasPrefix(r.Header.Get("Referer"), origin+"/embed/") ||
		(source == "hls2" && r.URL.RawQuery != hls2Query) || (source != "hls2" && r.URL.RawQuery != "") {
		f.badHeaders++
	}
	mode := f.mode[source]
	f.mu.Unlock()
	file := path.Base(r.URL.Path)
	isMaster := file == "master.m3u8" || file == "master.txt"
	if isMaster {
		f.mu.Lock()
		f.masters[source]++
		f.mu.Unlock()
	}
	switch mode {
	case mode504:
		http.Error(w, "<html><title>504 Gateway Timeout</title></html>", http.StatusGatewayTimeout)
		return
	case modeSlow504:
		select {
		case <-r.Context().Done():
		case <-time.After(slowWait):
			http.Error(w, "<html><title>504 Gateway Timeout</title></html>", http.StatusGatewayTimeout)
		}
		return
	case mode403:
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, "<!DOCTYPE html><title>Website Access Blocked</title><h1>Website Access Blocked</h1>restricted access to this website due to Terms of Service violations")
		return
	case mode404:
		http.NotFound(w, r)
		return
	case modeHTML:
		fmt.Fprint(w, "<html><body>Loading...</body></html>")
		return
	}
	switch {
	case isMaster:
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		fmt.Fprint(w, master(r.URL.RawQuery))
	case strings.HasPrefix(file, "index-f") && strings.HasSuffix(file, "-v1-a1.m3u8"):
		f.mu.Lock()
		f.medias = append(f.medias, source+" "+file)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		fmt.Fprint(w, f.media(r.URL.RawQuery))
	case strings.HasPrefix(file, "encryption") && strings.HasSuffix(file, ".key"):
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(file, "encryption"), ".key"))
		if err != nil || n < 0 || n >= len(testKeys) {
			f.count()
			http.NotFound(w, r)
			return
		}
		f.mu.Lock()
		f.keys++
		bad := f.badKey > 0
		if bad {
			f.badKey--
		}
		f.mu.Unlock()
		if bad {
			w.Write([]byte("XXXXXXXXXXXXXXXX"))
			return
		}
		w.Write(testKeys[n])
	case strings.HasPrefix(file, "seg-"):
		f.segment(w, r, path.Base(path.Dir(r.URL.Path)), file)
	default:
		f.count()
		http.NotFound(w, r)
	}
}

// segment serves the segments, with Range, cuts, statuses and blocks.
func (f *fake) segment(w http.ResponseWriter, r *http.Request, g, name string) {
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "seg-"), "-f3-v1-a1.ts"))
	f.mu.Lock()
	n -= f.seq
	if err != nil || n < 0 || n >= len(f.segs) || g != fmt.Sprintf("g%d", f.gen) {
		f.mu.Unlock()
		f.count()
		http.NotFound(w, r)
		return
	}
	rng := r.Header.Get("Range")
	if rng != "" {
		f.reqs = append(f.reqs, fmt.Sprintf("%d@%s", n, rng))
	} else {
		f.reqs = append(f.reqs, strconv.Itoa(n))
	}
	data, cut, status, block, ignore := f.encrypted(n), f.cut[n], f.status[n], f.block == n, f.ignoreRange
	wrap := f.wrap
	delete(f.cut, n)
	f.mu.Unlock()
	if wrap {
		data = pngWrap(data)
	}
	if status != 0 {
		http.Error(w, "nope", status)
		return
	}
	if block {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Write(data[:len(data)/2])
		w.(http.Flusher).Flush()
		select {
		case f.started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		return
	}
	start := 0
	if wrap {
		w.Header().Set("Content-Type", "image/png")
	} else {
		w.Header().Set("Content-Type", "video/mp2t")
	}
	w.Header().Set("Accept-Ranges", "bytes")
	if from, ok := strings.CutPrefix(rng, "bytes="); ok && !ignore {
		start, _ = strconv.Atoi(strings.TrimSuffix(from, "-"))
		if start >= len(data) {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(data)))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(data)-1, len(data)))
		w.Header().Set("Content-Length", strconv.Itoa(len(data)-start))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	}
	body := data[start:]
	if cut > 0 && cut < len(body) {
		// Fewer bytes than Content-Length: the connection ends mid-way.
		w.Write(body[:cut])
		return
	}
	w.Write(body)
}

func (f *fake) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.reqs...)
}

// checks fails on a stream request without the page's Referer and Origin
// (or hls2's token), and on any request to a link that is no page,
// playlist, key or segment.
func (f *fake) checks(t *testing.T) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.badHeaders != 0 || f.other != 0 {
		t.Errorf("%d stream requests without the page's Referer/Origin or token, %d other links asked", f.badHeaders, f.other)
	}
}

func (f *fake) setMode(source, mode string) {
	f.mu.Lock()
	f.mode[source] = mode
	f.mu.Unlock()
}

func (f *fake) setDial(host, how string) {
	f.mu.Lock()
	f.dial[host] = how
	f.mu.Unlock()
}

func (f *fake) reset() {
	f.mu.Lock()
	f.reqs, f.keys, f.medias, f.masters = nil, 0, nil, map[string]int{}
	f.mu.Unlock()
}

// packerFunc is the packer's function as packed pages have it (the long
// form; vstream.id's own page has the short while(c--) one, in
// testdata/embed_packed.js).
const packerFunc = `eval(function(p,a,c,k,e,d){e=function(c){return(c<a?'':e(parseInt(c/a)))+((c=c%a)>35?String.fromCharCode(c+29):c.toString(36))};if(!''.replace(/^/,String)){while(c--){d[e(c)]=k[c]||e(c)}k=[function(e){return d[e]}];e=function(){return'\\w+'};c=1};while(c--){if(k[c]){p=p.replace(new RegExp('\\b'+e(c)+'\\b','g'),k[c])}}return p}`

// pack packs src as Dean Edwards' packer does, in base radix.
func pack(src string, radix int) string {
	index := map[string]int{}
	var keys []string
	packed := wordRe.ReplaceAllStringFunc(src, func(w string) string {
		i, ok := index[w]
		if !ok {
			i = len(keys)
			index[w] = i
			if w == baseN(i, radix) {
				keys = append(keys, "")
			} else {
				keys = append(keys, w)
			}
		}
		return baseN(i, radix)
	})
	q := strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\n", `\n`).Replace
	return fmt.Sprintf("%s('%s',%d,%d,'%s'.split('|'),0,{}))", packerFunc, q(packed), radix, len(keys), strings.Join(keys, "|"))
}

// all reads ch until it is closed, failing after 20 s.
func all(t *testing.T, ch <-chan *DownloadProgress) (progress []float64, final *DownloadProgress) {
	t.Helper()
	timeout := time.After(20 * time.Second)
	for {
		select {
		case p, ok := <-ch:
			if !ok {
				if final == nil {
					t.Fatal("closed without a final value")
				}
				return progress, final
			}
			if final != nil {
				t.Fatalf("a value after the final one: %+v", p)
			}
			if p.IsCompleted || p.Err != nil {
				final = p
			} else {
				if p.Downloaded != nil {
					t.Errorf("a progress value with Downloaded: %+v", p)
				}
				progress = append(progress, p.Percent)
			}
		case <-timeout:
			t.Fatal("the channel was not closed in 20s")
		}
	}
}

func rising(t *testing.T, progress []float64) {
	t.Helper()
	for i, p := range progress {
		if p < 0 || p >= 100 || (i > 0 && p <= progress[i-1]) {
			t.Errorf("progress %v is not rising below 100", progress)
			return
		}
	}
}

// waitGone fails when a WithProgress goroutine still runs 5 s on.
func waitGone(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		buf := make([]byte, 1<<20)
		stacks := string(buf[:runtime.Stack(buf, true)])
		if !strings.Contains(stacks, "san_vidhide.progressChan") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a WithProgress goroutine is still running 5s after its end")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
