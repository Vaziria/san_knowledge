package san_avtub

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/wargasipil/san_ascii"
	"github.com/wargasipil/san_remote_apps"
	xv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/x/v1"
	"github.com/wargasipil/san_remote_apps/sites/x"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// XPost is a resource's X state: the ASCII clip made of it and its post on X. It lives in
// its own index next to the main one, keyed by Resource.ID, so the main index's Resource
// type (and San's existing index files, which san_btree ties to that type) stays as it is.
// Times are Unix seconds, 0 = not yet.
type XPost struct {
	ID string // the Resource's ID

	// The clip: a random ClipSeconds-long part from ClipStart, in Style.
	ClipPath    string // the .mp4 waiting to be posted; "" once posted, or when making it failed
	ClipStart   float64
	ClipSeconds float64
	Style       string // the style's name (or its key=value form when it has none)
	ClipAt      int64  // when the clip was made

	// The post. X's scheduler gives no link or id back, only the line it shows for the
	// post ("Will send on ...") and its time.
	PostedAt    int64  // when X took it (the SchedulePost call worked)
	ScheduledAt int64  // when X publishes it
	Shown       string // the line X showed for it
	Caption     string // the text posted

	Attempts  int    // post tries so far
	LastTryAt int64  // the last post try
	LastError string // the last failure (making the clip or posting); "" after a success
}

// Posted says whether X has taken the post.
func (p *XPost) Posted() bool { return p.PostedAt != 0 }

// XConverter makes the clip: san_ascii's probe and converter. Tests use a fake.
type XConverter interface {
	Probe(ctx context.Context, path string) (san_ascii.Probe, error)
	Convert(ctx context.Context, job san_ascii.Job) error
}

// ASCIIConverter is the real XConverter: ffprobe, then san_ascii.Convert (ffmpeg).
type ASCIIConverter struct{}

func (ASCIIConverter) Probe(ctx context.Context, path string) (san_ascii.Probe, error) {
	return san_ascii.ProbeVideo(ctx, path)
}

func (ASCIIConverter) Convert(ctx context.Context, job san_ascii.Job) error {
	return san_ascii.Convert(ctx, job)
}

// XClipOptions is how clips are made.
type XClipOptions struct {
	Dir     string            // where clips go, as <Dir>/<ID>.mp4
	Seconds float64           // the clip's length (X takes up to 140 s)
	Styles  []san_ascii.Style // one is picked at random per video
	MaxSide int               // the output's longer side in pixels; 0 = the source's size
	CRF     int               // x264 quality
	Preset  string            // x264 preset
	FPS     float64           // output frame rate; 0 = the source's
}

// XMaxSeconds is the longest video X takes from an account without Premium.
const XMaxSeconds = 140

// XClipHandler makes res's ASCII clip from res.LocalPath and fills st's clip fields.
type XClipHandler func(ctx context.Context, res *Resource, st *XPost) error

// ClipWindow picks the clip's part of a video duration seconds long: a uniformly random
// start in [0, duration-seconds], or the whole video when it is not longer than seconds
// (the user, 2026-12-03: "1c"). An unknown duration (0) starts at 0.
func ClipWindow(duration, seconds float64, rnd *rand.Rand) (start, length float64) {
	switch {
	case duration <= 0:
		return 0, seconds
	case duration <= seconds:
		return 0, duration
	}
	start = rnd.Float64() * (duration - seconds)
	// Whole milliseconds, as ffmpeg's -ss is given and the record shows it.
	start = float64(int64(start*1000)) / 1000
	return start, seconds
}

// PickStyle picks one of styles at random (the user, 2026-12-03: "2 random choose").
func PickStyle(styles []san_ascii.Style, rnd *rand.Rand) san_ascii.Style {
	return styles[rnd.IntN(len(styles))]
}

// NewXClipHandler cuts a random part of res.LocalPath and converts it to ASCII in a random
// style, writing <opt.Dir>/<res.ID>.mp4 (H.264 + AAC, faststart). rnd picks the part and
// the style.
func NewXClipHandler(opt XClipOptions, conv XConverter, rnd *rand.Rand) XClipHandler {
	return func(ctx context.Context, res *Resource, st *XPost) error {
		if res.LocalPath == "" {
			return errors.New("x clip: nothing downloaded")
		}
		if len(opt.Styles) == 0 {
			return errors.New("x clip: no styles")
		}

		p, err := conv.Probe(ctx, res.LocalPath)
		if err != nil {
			return fmt.Errorf("x clip: %w", err)
		}

		start, length := ClipWindow(p.Duration, opt.Seconds, rnd)
		style := PickStyle(opt.Styles, rnd)

		look, err := style.Options()
		if err != nil {
			return fmt.Errorf("x clip: %w", err)
		}
		look.Width, look.Height = san_ascii.FitSize(p.Width, p.Height, opt.MaxSide)

		err = os.MkdirAll(opt.Dir, 0o755)
		if err != nil {
			return fmt.Errorf("x clip: %w", err)
		}

		out, err := filepath.Abs(filepath.Join(opt.Dir, res.ID+".mp4"))
		if err != nil {
			return fmt.Errorf("x clip: %w", err)
		}

		job := san_ascii.Job{
			Input:    res.LocalPath,
			Output:   out,
			Start:    strconv.FormatFloat(start, 'f', 3, 64),
			Duration: strconv.FormatFloat(length, 'f', 3, 64),
			FPS:      opt.FPS,
			CRF:      opt.CRF,
			Preset:   opt.Preset,
			Options:  look,
		}

		err = conv.Convert(ctx, job)
		if err != nil {
			_ = os.Remove(out) // a half-written clip is no use
			return fmt.Errorf("x clip %s (%s from %.3fs): %w", res.ID, style.Label(), start, err)
		}

		st.ID = res.ID
		st.ClipPath = out
		st.ClipStart = start
		st.ClipSeconds = length
		st.Style = style.Label()
		st.ClipAt = time.Now().Unix()

		return nil
	}
}

// The placeholders of the X caption template.
const (
	CaptionTitle  = "{title}"  // the video's title
	CaptionTags   = "{tags}"   // its tags as hashtags: "#tag_one #two"
	CaptionVidara = "{vidara}" // its Vidara link
	CaptionStyle  = "{style}"  // the ASCII style's name
)

// XCaption fills the caption template tmpl for res. Over X's 280 (x.Weight, a link counting
// 23), the last hashtags are dropped first, then the title is shortened ("..." at the end);
// an error when even that does not fit.
func XCaption(tmpl string, res *Resource, style string) (string, error) {
	tags := hashtags(res.Tags)
	title := []rune(strings.TrimSpace(res.Title))

	render := func(title string, tags []string) string {
		r := strings.NewReplacer(
			CaptionTitle, title,
			CaptionTags, strings.Join(tags, " "),
			CaptionVidara, res.VidaraUploadedLink,
			CaptionStyle, style,
		)
		return strings.TrimSpace(r.Replace(tmpl))
	}

	text := render(string(title), tags)
	for x.Weight(text) > x.MaxText && len(tags) > 0 {
		tags = tags[:len(tags)-1]
		text = render(string(title), tags)
	}

	for x.Weight(text) > x.MaxText && len(title) > 0 {
		title = title[:len(title)-1]
		text = render(strings.TrimSpace(string(title))+"...", tags)
	}

	if x.Weight(text) > x.MaxText {
		return "", fmt.Errorf("x caption: %d in X's count even without tags and title, more than its %d", x.Weight(text), x.MaxText)
	}
	if text == "" {
		return "", errors.New("x caption: empty")
	}

	return text, nil
}

// hashtags turns tags into #hashtags: letters, digits and _ only (a space becomes _),
// without empty ones and repeats (case-insensitive).
func hashtags(tags []string) []string {
	var out []string
	seen := map[string]bool{}

	for _, tag := range tags {
		var b strings.Builder
		for _, r := range strings.TrimSpace(tag) {
			switch {
			case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_':
				b.WriteRune(r)
			case unicode.IsSpace(r) || r == '-':
				b.WriteRune('_')
			}
		}

		t := strings.Trim(b.String(), "_")
		if t == "" || seen[strings.ToLower(t)] {
			continue
		}
		seen[strings.ToLower(t)] = true
		out = append(out, "#"+t)
	}

	return out
}

// XPostHandler posts st's clip on X for res and fills st's post fields.
type XPostHandler func(ctx context.Context, res *Resource, st *XPost) error

// NewXPostHandler posts through San Remote's X service, in the browser remote names: one
// post, the caption template filled (XCaption) and the clip attached. San Remote's api only
// schedules (it has no "post now"), and X wants the time at least x.MinLead ahead on a
// whole minute, so the post is scheduled lead from now, rounded up to the next minute: the
// nearest time X allows.
func NewXPostHandler(remote *san_remote_apps.Client, caption string, lead time.Duration, now func() time.Time) XPostHandler {
	return func(ctx context.Context, res *Resource, st *XPost) error {
		if st.ClipPath == "" {
			return errors.New("x post: no clip")
		}

		text, err := XCaption(caption, res, st.Style)
		if err != nil {
			return err
		}

		at := ScheduleAt(now(), lead)

		r, err := remote.X().SchedulePost(ctx, &xv1.SchedulePostRequest{
			Posts: []*xv1.Post{{Text: text, Media: []string{st.ClipPath}}},
			At:    timestamppb.New(at),
		})
		if err != nil {
			return fmt.Errorf("x post %s: %w", res.ID, err)
		}

		st.PostedAt = now().Unix()
		st.ScheduledAt = at.Unix()
		if r.GetAt() != nil {
			st.ScheduledAt = r.GetAt().AsTime().Unix()
		}
		st.Shown = r.GetShown()
		st.Caption = text

		return nil
	}
}

// ScheduleAt is now + lead, rounded up to a whole minute, never under x.MinLead ahead.
func ScheduleAt(now time.Time, lead time.Duration) time.Time {
	lead = max(lead, x.MinLead)
	at := now.Add(lead)
	if t := at.Truncate(time.Minute); !t.Equal(at) {
		at = t.Add(time.Minute)
	}
	return at
}
