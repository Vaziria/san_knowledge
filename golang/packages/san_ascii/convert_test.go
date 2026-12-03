package san_ascii

import (
	"context"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func needFFmpeg(t *testing.T) {
	t.Helper()
	for _, bin := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " not on PATH")
		}
	}
}

// testVideo makes a 2 s 320x240 clip with a moving pattern and a tone.
func testVideo(t *testing.T) string {
	t.Helper()
	in := filepath.Join(t.TempDir(), "in.mp4")
	out, err := exec.Command("ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25:duration=2",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", in).CombinedOutput()
	if err != nil {
		t.Fatalf("make test video: %v: %s", err, out)
	}
	return in
}

func probeStreams(t *testing.T, path string) string {
	t.Helper()
	out, err := exec.Command("ffprobe", "-v", "error",
		"-show_entries", "stream=codec_type,width,height,nb_frames", "-of", "compact", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func smallJob(in, out string) Job {
	opt := DefaultOptions()
	opt.Cols = 40
	return Job{Input: in, Output: out, FPS: 10, Options: opt, Preset: "ultrafast"}
}

func TestConvertVideoWithAudio(t *testing.T) {
	needFFmpeg(t)
	in := testVideo(t)
	out := filepath.Join(t.TempDir(), "out.mp4")
	job := smallJob(in, out)
	var started, frames, estimate int
	job.Started = func(r *Renderer, fps float64, n int) { started++; estimate = n }
	job.Progress = func(n int) { frames = n }
	if err := Convert(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if started != 1 || frames != 20 || estimate != 20 {
		t.Fatalf("started %d times, %d frames, estimated %d; want 1, 20, 20", started, frames, estimate)
	}
	s := probeStreams(t, out)
	for _, want := range []string{"codec_type=video|width=320|height=240|nb_frames=20", "codec_type=audio"} {
		if !strings.Contains(s, want) {
			t.Fatalf("output streams:\n%s\nwant %q", s, want)
		}
	}
}

func TestConvertClipNoAudio(t *testing.T) {
	needFFmpeg(t)
	in := testVideo(t)
	out := filepath.Join(t.TempDir(), "out.mkv")
	job := smallJob(in, out)
	job.Start, job.Duration, job.NoAudio = "0.5", "1", true
	if err := Convert(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	s := probeStreams(t, out)
	if strings.Contains(s, "audio") || !strings.Contains(s, "width=320|height=240") {
		t.Fatalf("output streams:\n%s", s)
	}
}

func TestConvertOddSizeIsMadeEven(t *testing.T) {
	needFFmpeg(t)
	in := testVideo(t)
	out := filepath.Join(t.TempDir(), "out.mp4")
	job := smallJob(in, out)
	job.Options.Width, job.Options.Height = 301, 171
	if err := Convert(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if s := probeStreams(t, out); !strings.Contains(s, "width=302|height=172") {
		t.Fatalf("output streams:\n%s", s)
	}
}

func TestConvertPNGFrame(t *testing.T) {
	needFFmpeg(t)
	in := testVideo(t)
	out := filepath.Join(t.TempDir(), "frame.png")
	job := smallJob(in, out)
	job.Start = "1"
	if err := Convert(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 320 || b.Dy() != 240 {
		t.Fatalf("png is %v", b)
	}
}

func TestConvertGIF(t *testing.T) {
	needFFmpeg(t)
	in := testVideo(t)
	out := filepath.Join(t.TempDir(), "out.gif")
	job := smallJob(in, out)
	job.Duration = "0.5"
	if err := Convert(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if s := probeStreams(t, out); !strings.Contains(s, "codec_type=video|width=320|height=240") {
		t.Fatalf("output streams:\n%s", s)
	}
}

func TestConvertErrors(t *testing.T) {
	needFFmpeg(t)
	in := testVideo(t)
	dir := t.TempDir()
	cases := map[string]struct {
		job  Job
		want string
	}{
		"bad ext":    {smallJob(in, filepath.Join(dir, "x.avi")), "output must be"},
		"no input":   {smallJob(filepath.Join(dir, "missing.mp4"), filepath.Join(dir, "x.mp4")), "ffprobe"},
		"past end":   {func() Job { j := smallJob(in, filepath.Join(dir, "x.mp4")); j.Start = "50"; return j }(), "no frames"},
		"bad output": {smallJob(in, filepath.Join(dir, "no", "such", "dir", "x.mp4")), "ffmpeg encode"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := Convert(context.Background(), c.job)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want it to mention %q", err, c.want)
			}
		})
	}
}

func TestConvertCancel(t *testing.T) {
	needFFmpeg(t)
	in := testVideo(t)
	ctx, cancel := context.WithCancel(context.Background())
	job := smallJob(in, filepath.Join(t.TempDir(), "x.mp4"))
	job.Progress = func(n int) {
		if n == 3 {
			cancel()
		}
	}
	if err := Convert(ctx, job); err != context.Canceled {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
