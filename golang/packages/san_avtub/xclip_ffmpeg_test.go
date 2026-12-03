package san_avtub

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wargasipil/san_ascii"
)

// TestXClipWithFFmpeg makes a real clip with ffmpeg from a generated video (skipped
// without ffmpeg): H.264 + AAC, the clip's length, the longer side scaled to MaxSide.
func TestXClipWithFFmpeg(t *testing.T) {
	for _, bin := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not on PATH", bin)
		}
	}

	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp4")
	out, err := exec.Command("ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=480x270:rate=25:duration=12",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=12",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", src).CombinedOutput()
	if err != nil {
		t.Fatalf("make the test video: %v: %s", err, out)
	}

	bg := 0.6
	clip := NewXClipHandler(XClipOptions{
		Dir: filepath.Join(dir, "x"), Seconds: 3, MaxSide: 640, CRF: 23, Preset: "ultrafast", FPS: 25,
		Styles: []san_ascii.Style{{Name: "color-blocks", Charset: "blocks", Cols: 90, Background: &bg}},
	}, ASCIIConverter{}, seeded(11))

	res := &Resource{ID: "00000000000000cc", LocalPath: src}
	var st XPost
	if err := clip(context.Background(), res, &st); err != nil {
		t.Fatal(err)
	}
	if st.ClipStart < 0 || st.ClipStart > 9 || st.Style != "color-blocks" {
		t.Fatalf("state %+v", st)
	}

	probe, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_name,width,height:format=duration",
		"-of", "default=nw=1", st.ClipPath).Output()
	if err != nil {
		t.Fatal(err)
	}
	p := string(probe)
	for _, want := range []string{"codec_name=h264", "codec_name=aac", "width=640", "height=360"} {
		if !strings.Contains(p, want) {
			t.Fatalf("clip lacks %s:\n%s", want, p)
		}
	}

	got, err := san_ascii.ProbeVideo(context.Background(), st.ClipPath)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(got.Duration-3) > 0.3 {
		t.Fatalf("clip lasts %.2fs, want 3", got.Duration)
	}

	fi, _ := os.Stat(st.ClipPath)
	t.Logf("clip %s from %.3fs: %d KB", st.Style, st.ClipStart, fi.Size()/1024)
}
