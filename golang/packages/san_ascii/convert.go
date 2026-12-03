package san_ascii

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
)

// Job is one conversion: a video (or image) in, an ASCII video, GIF or
// single PNG frame out.
type Job struct {
	Input  string
	Output string // .mp4, .mkv or .mov (H.264), .gif, or .png (one frame)

	Start    string  // optional start time, ffmpeg syntax ("12.5", "00:01:05")
	Duration string  // optional length, ffmpeg syntax ("10")
	FPS      float64 // output frame rate; 0 keeps the source's
	NoAudio  bool    // drop the source's audio (always dropped for .gif/.png)
	CRF      int     // x264 quality, lower is better (default 18)
	Preset   string  // x264 preset (default "medium")

	// Options is the look. Width and Height 0 mean the source's size.
	Options Options

	// Started, when set, is called once the grid is laid out, with the
	// output frame rate and an estimate of the frame count (0 if unknown).
	Started func(r *Renderer, fps float64, frames int)
	// Progress, when set, is called after every frame with the count so far.
	Progress func(frames int)
}

// Probe is what Convert needs to know about the input.
type Probe struct {
	Width, Height int
	FPS           float64 // 0 if unknown
	Duration      float64 // seconds, 0 if unknown
}

// ProbeVideo reads the first video stream's size, frame rate and duration
// with ffprobe.
func ProbeVideo(ctx context.Context, path string) (Probe, error) {
	cmd := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-select_streams", "v:0",
		"-show_entries", "stream=width,height,avg_frame_rate,r_frame_rate:format=duration",
		"-of", "json", path)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return Probe{}, fmt.Errorf("ffprobe %s: %v: %s", path, err, strings.TrimSpace(stderr.String()))
	}
	var j struct {
		Streams []struct {
			Width        int    `json:"width"`
			Height       int    `json:"height"`
			AvgFrameRate string `json:"avg_frame_rate"`
			RFrameRate   string `json:"r_frame_rate"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &j); err != nil {
		return Probe{}, fmt.Errorf("ffprobe %s: %w", path, err)
	}
	if len(j.Streams) == 0 || j.Streams[0].Width == 0 {
		return Probe{}, fmt.Errorf("%s has no video stream", path)
	}
	s := j.Streams[0]
	p := Probe{Width: s.Width, Height: s.Height}
	if p.FPS = parseRate(s.AvgFrameRate); p.FPS == 0 {
		p.FPS = parseRate(s.RFrameRate)
	}
	p.Duration, _ = strconv.ParseFloat(j.Format.Duration, 64)
	return p, nil
}

// parseRate reads ffprobe's "30000/1001" style rates; 0 when unknown.
func parseRate(s string) float64 {
	num, den, ok := strings.Cut(s, "/")
	n, err1 := strconv.ParseFloat(num, 64)
	d := 1.0
	var err2 error
	if ok {
		d, err2 = strconv.ParseFloat(den, 64)
	}
	if err1 != nil || err2 != nil || d == 0 || n <= 0 {
		return 0
	}
	return n / d
}

// ParseTime reads the ffmpeg time forms used for Start and Duration:
// seconds ("12.5"), "MM:SS" or "HH:MM:SS(.ms)".
func ParseTime(s string) (float64, bool) {
	if s == "" {
		return 0, false
	}
	parts := strings.Split(s, ":")
	if len(parts) > 3 {
		return 0, false
	}
	total := 0.0
	for _, p := range parts {
		v, err := strconv.ParseFloat(p, 64)
		if err != nil || v < 0 {
			return 0, false
		}
		total = total*60 + v
	}
	return total, true
}

// Convert runs ffmpeg (decode, scaled to the grid) -> Renderer -> ffmpeg
// (encode, with the source's audio). Frames flow through three goroutines,
// so decoding, drawing and encoding overlap. Cancel ctx to stop: both ffmpeg
// processes are killed.
func Convert(ctx context.Context, job Job) error {
	if job.Input == "" || job.Output == "" {
		return errors.New("san_ascii: input and output are required")
	}
	ext := strings.ToLower(filepath.Ext(job.Output))
	switch ext {
	case ".mp4", ".mkv", ".mov", ".gif", ".png":
	default:
		return fmt.Errorf("san_ascii: output must be .mp4, .mkv, .mov, .gif or .png, not %q", ext)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	p, err := ProbeVideo(ctx, job.Input)
	if err != nil {
		return err
	}
	opt := job.Options
	if opt.Width == 0 {
		opt.Width = p.Width
	}
	if opt.Height == 0 {
		opt.Height = p.Height
	}
	if ext != ".png" && ext != ".gif" {
		// H.264 in yuv420p needs even sizes.
		opt.Width += opt.Width % 2
		opt.Height += opt.Height % 2
	}
	r, err := NewRenderer(opt)
	if err != nil {
		return err
	}
	cols, rows := r.Grid()

	fps := job.FPS
	if fps <= 0 {
		fps = p.FPS
	}
	if fps <= 0 {
		fps = 30
	}
	fpsArg := strconv.FormatFloat(fps, 'f', -1, 64)

	frames := 0
	if ext == ".png" {
		frames = 1
	} else if dur := p.Duration; dur > 0 {
		if s, ok := ParseTime(job.Start); ok {
			dur -= s
		}
		if d, ok := ParseTime(job.Duration); ok {
			dur = min(dur, d)
		}
		frames = max(int(dur*fps+0.5), 0)
	}
	if job.Started != nil {
		job.Started(r, fps, frames)
	}

	// Decoder: the source scaled straight to the grid, one pixel per cell.
	seek := func() []string {
		var a []string
		if job.Start != "" {
			a = append(a, "-ss", job.Start)
		}
		return a
	}
	length := func() []string {
		if job.Duration != "" {
			return []string{"-t", job.Duration}
		}
		return nil
	}
	decArgs := []string{"-v", "error", "-nostdin"}
	decArgs = append(decArgs, seek()...)
	decArgs = append(decArgs, "-i", job.Input)
	decArgs = append(decArgs, length()...)
	decArgs = append(decArgs, "-map", "0:v:0",
		"-vf", fmt.Sprintf("fps=%s,scale=%d:%d:flags=area,format=rgb24", fpsArg, cols, rows))
	if ext == ".png" {
		decArgs = append(decArgs, "-frames:v", "1")
	}
	decArgs = append(decArgs, "-f", "rawvideo", "-pix_fmt", "rgb24", "-")
	dec := exec.CommandContext(ctx, "ffmpeg", decArgs...)
	var decErr bytes.Buffer
	dec.Stderr = &decErr
	decOut, err := dec.StdoutPipe()
	if err != nil {
		return err
	}
	if err := dec.Start(); err != nil {
		return fmt.Errorf("start ffmpeg: %w", err)
	}

	srcSize := cols * rows * 3
	dstSize := opt.Width * opt.Height * 3

	if ext == ".png" {
		src := make([]byte, srcSize)
		_, rerr := io.ReadFull(decOut, src)
		_, _ = io.Copy(io.Discard, decOut)
		werr := dec.Wait()
		if rerr != nil {
			return fmt.Errorf("decode: no frame (%v %v): %s", rerr, werr, strings.TrimSpace(decErr.String()))
		}
		dst := make([]byte, dstSize)
		r.Render(dst, src)
		if job.Progress != nil {
			job.Progress(1)
		}
		return writePNG(job.Output, dst, opt.Width, opt.Height)
	}

	// Encoder.
	encArgs := []string{"-v", "error", "-nostdin", "-y",
		"-f", "rawvideo", "-pix_fmt", "rgb24", "-s", fmt.Sprintf("%dx%d", opt.Width, opt.Height),
		"-framerate", fpsArg, "-i", "-"}
	audio := !job.NoAudio && ext != ".gif"
	if audio {
		encArgs = append(encArgs, seek()...)
		encArgs = append(encArgs, length()...)
		encArgs = append(encArgs, "-i", job.Input, "-map", "0:v:0", "-map", "1:a:0?",
			"-c:a", "aac", "-b:a", "192k", "-shortest")
	}
	if ext == ".gif" {
		encArgs = append(encArgs, "-vf",
			"split[a][b];[a]palettegen=stats_mode=diff[p];[b][p]paletteuse=dither=bayer:bayer_scale=3")
	} else {
		crf := job.CRF
		if crf <= 0 {
			crf = 18
		}
		preset := job.Preset
		if preset == "" {
			preset = "medium"
		}
		encArgs = append(encArgs, "-c:v", "libx264", "-preset", preset, "-crf", strconv.Itoa(crf),
			"-pix_fmt", "yuv420p")
		if ext == ".mp4" || ext == ".mov" {
			encArgs = append(encArgs, "-movflags", "+faststart")
		}
	}
	encArgs = append(encArgs, job.Output)
	enc := exec.CommandContext(ctx, "ffmpeg", encArgs...)
	var encErr bytes.Buffer
	enc.Stderr = &encErr
	encIn, err := enc.StdinPipe()
	if err != nil {
		_ = dec.Process.Kill()
		_ = dec.Wait()
		return err
	}
	if err := enc.Start(); err != nil {
		_ = dec.Process.Kill()
		_ = dec.Wait()
		return fmt.Errorf("start ffmpeg: %w", err)
	}

	// Pipeline: reader -> (render here) -> writer, with recycled buffers.
	const nSrc, nDst = 4, 3
	freeSrc := make(chan []byte, nSrc)
	for range nSrc {
		freeSrc <- make([]byte, srcSize)
	}
	freeDst := make(chan []byte, nDst)
	for range nDst {
		freeDst <- make([]byte, dstSize)
	}
	srcCh := make(chan []byte, nSrc)
	dstCh := make(chan []byte, nDst)

	var readErr error
	go func() {
		defer close(srcCh)
		for {
			buf := <-freeSrc
			if _, err := io.ReadFull(decOut, buf); err != nil {
				if err != io.EOF && err != io.ErrUnexpectedEOF {
					readErr = err
				}
				return
			}
			srcCh <- buf
		}
	}()

	var writeErr error
	var writeFailed atomic.Bool
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for buf := range dstCh {
			if writeErr == nil {
				if _, err := encIn.Write(buf); err != nil {
					writeErr = err
					writeFailed.Store(true)
				}
			}
			freeDst <- buf
		}
	}()

	n := 0
	stopped := false
	for src := range srcCh {
		if writeFailed.Load() || ctx.Err() != nil {
			stopped = true
			freeSrc <- src
			break
		}
		dst := <-freeDst
		r.Render(dst, src)
		freeSrc <- src
		dstCh <- dst
		n++
		if job.Progress != nil {
			job.Progress(n)
		}
	}
	if stopped {
		_ = dec.Process.Kill()
		for src := range srcCh {
			freeSrc <- src
		}
	}
	close(dstCh)
	<-writerDone
	_ = encIn.Close()
	encWait := enc.Wait()
	decWait := dec.Wait()

	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case encWait != nil || writeErr != nil:
		return fmt.Errorf("ffmpeg encode: %v: %s", errors.Join(encWait, writeErr), strings.TrimSpace(encErr.String()))
	case !stopped && decWait != nil:
		return fmt.Errorf("ffmpeg decode: %v: %s", decWait, strings.TrimSpace(decErr.String()))
	case readErr != nil:
		return fmt.Errorf("read frames: %w", readErr)
	case n == 0:
		_ = os.Remove(job.Output)
		return fmt.Errorf("no frames decoded (is -ss past the end?): %s", strings.TrimSpace(decErr.String()))
	}
	return nil
}

func writePNG(path string, rgb []byte, w, h int) error {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i, j := 0, 0; i+2 < len(rgb); i, j = i+3, j+4 {
		img.Pix[j], img.Pix[j+1], img.Pix[j+2], img.Pix[j+3] = rgb[i], rgb[i+1], rgb[i+2], 255
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
