package vidara

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wargasipil/san_remote/pagetest"
)

// The tests read the fake page's bar at once rather than once a second.
func init() { sentPoll = time.Millisecond }

type told struct {
	pct         float64
	speed, left string
}

// bars is a page sending the file: the template's line before the bytes,
// halfway, then complete.
var bars = []pagetest.Bar{
	{Percent: 0, Speed: "Upload speed: 0 Kb/s"},
	{Percent: 50, Speed: "Upload speed: 2.1 Mb/s", Left: "10 sec left"},
	{Percent: 100, Speed: "Upload complete!"},
}

// The whole upload tells its progress in order: the file into the page
// (0 to 5, by piece), the page's bar (5 to 95, with its own speed and
// time-left text), the Export page's link (97) and My videos (98); 100 is
// only the video returned. Each whole-upload test takes a person's pauses
// (seconds), so they run alongside each other.
func TestUploadProgress(t *testing.T) {
	t.Parallel()
	s := &Service{B: &pagetest.Uploader{Bars: bars}}
	var got []told
	v, err := s.UploadProgress(context.Background(), Upload{File: sized(t, "clip.mp4", MinSize)}, func(pct float64, speed, left string) {
		got = append(got, told{pct, speed, left})
	})
	if err != nil {
		t.Fatal(err)
	}
	if v.Code != pagetest.UploadedCode || v.URL != "https://vidara.to/v/"+pagetest.UploadedCode {
		t.Errorf("video = %+v", v)
	}
	want := []told{
		{0, "", ""},
		{2, "", ""}, {4, "", ""}, {5, "", ""}, // 10 MiB in 4 MiB pieces
		{5, "Upload speed: 0 Kb/s", ""},
		{50, "Upload speed: 2.1 Mb/s", "10 sec left"},
		{95, "", ""},
		{97, "", ""},
		{98, "", ""},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("progress =\n%v\nwant\n%v", got, want)
	}
}

// Upload, without a hook, is UploadProgress with nil: the same video.
func TestUploadNoProgress(t *testing.T) {
	t.Parallel()
	v, err := (&Service{B: &pagetest.Uploader{Bars: bars}}).Upload(context.Background(), Upload{File: sized(t, "clip.mp4", MinSize)})
	if err != nil || v.Code != pagetest.UploadedCode {
		t.Fatalf("video %+v, %v", v, err)
	}
}

// Vidara's error mid-way ends the upload with it, the progress told so far
// stopping below the bytes' end.
func TestUploadProgressRefused(t *testing.T) {
	t.Parallel()
	b := &pagetest.Uploader{Bars: bars[:2], Fail: "File is too big"}
	var got []float64
	_, err := (&Service{B: b}).UploadProgress(context.Background(), Upload{File: sized(t, "clip.mp4", MinSize)}, func(pct float64, _, _ string) {
		got = append(got, pct)
	})
	if !errors.Is(err, ErrPage) || !strings.Contains(err.Error(), "File is too big") {
		t.Fatalf("err = %v", err)
	}
	if len(got) == 0 || got[len(got)-1] != 50 {
		t.Errorf("progress = %v, want it to end at 50", got)
	}
}

// rising never goes back, drops repeats and keeps to 0..100.
func TestRising(t *testing.T) {
	var got []told
	r := rising(func(pct float64, speed, left string) { got = append(got, told{pct, speed, left}) })
	r(0, "", "")
	r(0, "", "")
	r(10, "a", "")
	r(5, "b", "")
	r(10, "b", "")
	r(120, "", "")
	if want := "[{0  } {10 a } {10 b } {100  }]"; fmt.Sprint(got) != want {
		t.Errorf("told %v, want %s", got, want)
	}
	rising(nil)(1, "", "")
}
