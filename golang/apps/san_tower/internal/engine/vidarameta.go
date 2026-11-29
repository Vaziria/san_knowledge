package engine

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/structpb"

	"github.com/wargasipil/san_vidara"

	v1 "github.com/wargasipil/san_tower/gen/san/tower/v1"
	"github.com/wargasipil/san_tower/internal/moviemov"
)

// Vidara Metadata (the user, 2026-11-08: "Can we have vidara metadata node
// video, it contain thumbnail and duration, remove node thumbnail"). It took
// the place of Vidara Thumbnail (the user, 2026-11-08: "can we have get
// thumbnail url from vidara video ?, use this sample
// https://vidara.to/v/8SdwOuKAAk92t", then "Yes" to downloading the picture
// by default, so MovieMov keeps a copy that outlives Vidara's domain
// changes). It reads over plain HTTP, without San Remote or a browser, the
// way Vidara's player does, through the san_vidara package
// (san_vidara.Client.Metadata: the video's page, the player's /api/stream,
// the master playlist's best stream and its playlist; the user,
// 2026-11-29: "4a"). The fetching and parsing live there; the node's
// outputs, warnings and the run-folder thumbnail file stay here.
//
// What comes after the page only adds to it: when a later part fails, the
// step still gives what it found, with a warning saying which part.

// The Thumbnail setting's options; Download is the default.
const (
	vidaraDownload = "Download"
	vidaraLinkOnly = "Link Only"
)

var vidaraMetadataKind = &kind{
	StepKind: &v1.StepKind{
		Kind: "vidara-metadata", Title: "Vidara Metadata", Category: "Social",
		Group:       "Vidara",
		Description: "Reads a Vidara video's details over plain HTTP, without a browser or San Remote: its title, its thumbnail, and from its HLS stream its duration, picture size, frame rate, bitrate and codecs. Link is the video's link (https://vidara.to/v/<code>, the player's /e/<code>, on vidara.so or another of Vidara's domains), its <iframe> code, or its code. The video's page is read first (its og:image, its title, the player's host), then the player's /api/stream, the stream's master playlist (its best stream) and that stream's playlist, whose segments add up to Duration. Thumbnail Download (the default) saves the picture in the run's own folder, removed when the run ends: Thumbnail is its file and Thumbnail URL its link. Link Only downloads nothing and gives only Thumbnail URL. Link one of the two into MovieMov Upload Movie, Thumbnail or Thumbnail URL, never both: given both it refuses. Vidara's thumbnails are small (320x132), not 16:9. Duration is in seconds (224.84), Duration Minutes in whole minutes, at least 1, for MovieMov Upload Movie's Duration (4), Duration Text 3:45 or 1:02:03. Width, Height, Frame Rate, Bitrate (bits a second) and Codecs are the best stream's, Vidara's own encoding of the video; Subtitles is the list of its subtitles; Metadata holds all of it as one object. Found fires when Vidara has the video (a thumbnail or a stream), Not Found when it has not (a link that is not Vidara's, a video that is gone: a warning), then Done either way. When the stream cannot be read, Found still fires with the rest and the stream's outputs empty, and a warning says which part failed. Own Thumbnail, when given (a Telegram Form's photo answer), is passed on as Thumbnail and Vidara's picture is not downloaded; the rest is still read, and Vidara not answering at all is then a warning (only Done fires) instead of a failure.",
		Outputs: []*v1.Socket{sock("Done", Event), sock("Found", Event), sock("Not Found", Event),
			sock("Title", Text), sock("Video ID", Text), sock("Embed URL", Text), sock("Thumbnail", Text), sock("Thumbnail URL", Text),
			sock("Duration", Text), sock("Duration Minutes", Text), sock("Duration Text", Text),
			sock("Width", Text), sock("Height", Text), sock("Frame Rate", Text), sock("Bitrate", Text), sock("Codecs", Text),
			sock("Subtitles", Object), sock("Metadata", Object)},
		Settings: []*v1.Setting{{Name: "Thumbnail", Options: []string{vidaraDownload, vidaraLinkOnly}}},
		Inputs: []*v1.Socket{sock("Event", Event),
			hint("https://vidara.to/v/8SdwOuKAAk92t, the <iframe> code or 8SdwOuKAAk92t", field("Link")),
			hint("Empty: Vidara's; a file of your own (a Telegram Form's photo) is used instead", field("Own Thumbnail"))},
	},
	run: vidaraMetadata,
}

// vidaraClient reads Vidara's pages, its API, playlists and pictures: each
// answer within 20 seconds, as a page is some 20-50 KB, a playlist 2 KB and
// a thumbnail 4 KB. Tests point its transport at a fake.
var vidaraClient = &http.Client{Timeout: 20 * time.Second}

// vidaraUA is the browser's User-Agent san_vidara sends.
const vidaraUA = san_vidara.UserAgent

// vidaraImageMax is the most read of a picture: what MovieMov takes
// (2 MB), Vidara's being some 4 KB.
const vidaraImageMax = moviemov.MaxThumbnail

// vidaraMeta is what the step found of a video; a zero number is not known.
type vidaraMeta struct {
	code, title, embed, thumbnail, thumbnailURL string
	thumbWidth, thumbHeight                     int
	duration                                    float64 // seconds, to the millisecond
	width, height, bitrate, averageBitrate      int
	frameRate                                   float64
	codecs, subtitleLang                        string
	subtitles                                   []any
}

func vidaraMetadata(c *call) error {
	mode := cmp.Or(c.setting("Thumbnail"), vidaraDownload)
	if mode != vidaraDownload && mode != vidaraLinkOnly {
		return fmt.Errorf("Thumbnail %q: pick Download or Link Only", mode)
	}
	m := &vidaraMeta{}
	raw := strings.TrimSpace(c.text("Link"))
	own := strings.TrimSpace(c.text("Own Thumbnail"))
	m.thumbnail = own
	if raw == "" {
		return fmt.Errorf("Link %w: give a Vidara video's link (https://vidara.to/v/...), its <iframe> code or its code", errEmpty)
	}
	// The link is checked before anything is asked.
	switch _, _, err := san_vidara.ParseLink(raw); {
	case errors.Is(err, san_vidara.ErrNotVidara):
		return m.notFound(c, err.Error())
	case err != nil:
		return err
	}
	if own != "" {
		c.logf(v1.LogLevel_LOG_LEVEL_INFO, "Own Thumbnail %s is used: Vidara's picture is not downloaded", path.Base(filepath.ToSlash(own)))
	}

	vd := san_vidara.New(san_vidara.WithHTTPClient(vidaraClient), san_vidara.WithThumbnailMax(vidaraImageMax))
	md, err := vd.Metadata(c.ctx, raw)
	m.code, m.embed = md.Code, md.EmbedURL
	for _, n := range md.Notes {
		c.logf(v1.LogLevel_LOG_LEVEL_INFO, "%s", n)
	}
	switch {
	case errors.Is(err, san_vidara.ErrUnreachable) && own != "":
		// The picture is had: the rest is extra, so no failure.
		c.logf(v1.LogLevel_LOG_LEVEL_WARNING, "no details from Vidara, only Own Thumbnail: %v", err)
		m.put(c)
		c.fire(Done)
		return nil
	case errors.Is(err, san_vidara.ErrNotFound):
		m.title = md.Title
		return m.notFound(c, err.Error())
	case err != nil:
		return err
	}
	m.title = md.Title

	stream := md.StreamErr == nil
	if !stream {
		c.logf(v1.LogLevel_LOG_LEVEL_WARNING, "no stream details (duration, size): %v", md.StreamErr)
	} else {
		for _, s := range md.Subtitles {
			m.subtitles = append(m.subtitles, s.Raw)
		}
		m.subtitleLang = md.DefaultSubtitle
		m.width, m.height, m.frameRate = md.Width, md.Height, md.FrameRate
		m.bitrate, m.averageBitrate, m.codecs = md.Bitrate, md.AverageBitrate, md.Codecs
		m.duration = md.Duration
		if md.PlaylistErr != nil {
			c.logf(v1.LogLevel_LOG_LEVEL_WARNING, "no duration: %v", md.PlaylistErr)
		}
	}
	pic, why := md.ThumbnailURL, md.ThumbnailWhy

	name := m.code
	if m.title != "" {
		name = fmt.Sprintf("%s %q", m.code, m.title)
	}
	thumb := ""
	switch {
	case own != "":
		thumb = "Own Thumbnail " + path.Base(filepath.ToSlash(own))
	case pic == "":
		thumb = "no thumbnail"
		c.logf(v1.LogLevel_LOG_LEVEL_WARNING, "no thumbnail: %s", why)
	case mode == vidaraLinkOnly:
		m.thumbnailURL = pic
		thumb = "thumbnail " + pic + ", kept as a link"
	default:
		m.thumbnailURL = pic
		size, gone, err := vidaraPicture(c, vd, m, pic, md.ThumbnailReferer)
		switch {
		case err != nil:
			return err
		case gone != "" && !stream:
			return m.notFound(c, gone)
		case gone != "":
			m.thumbnailURL = ""
			c.logf(v1.LogLevel_LOG_LEVEL_WARNING, "no thumbnail: %s", gone)
			thumb = "no thumbnail"
		default:
			thumb = fmt.Sprintf("thumbnail %s (%s), saved for this run as %s", pic, size, path.Base(m.thumbnail))
		}
	}
	c.logf(v1.LogLevel_LOG_LEVEL_INFO, "%s: %s; %s", name, m.streamText(), thumb)
	m.put(c)
	c.fire("Found")
	c.fire(Done)
	return nil
}

// notFound fires Not Found and Done, with no Vidara thumbnail (Own
// Thumbnail stays), saying why as a warning.
func (m *vidaraMeta) notFound(c *call, why string) error {
	m.thumbnailURL = ""
	c.logf(v1.LogLevel_LOG_LEVEL_WARNING, "no Vidara video: %s", why)
	m.put(c)
	c.fire("Not Found")
	c.fire(Done)
	return nil
}

// streamText is the stream's part of the log line: "3:45 (224.84 s),
// 1920x792, 30 fps, 3.0 Mbps, avc1.640028,mp4a.40.2".
func (m *vidaraMeta) streamText() string {
	var parts []string
	if m.duration > 0 {
		parts = append(parts, fmt.Sprintf("%s (%s s)", durationText(m.duration), numberText(m.duration)))
	}
	if m.width > 0 && m.height > 0 {
		parts = append(parts, fmt.Sprintf("%dx%d", m.width, m.height))
	}
	if m.frameRate > 0 {
		parts = append(parts, numberText(m.frameRate)+" fps")
	}
	if m.bitrate > 0 {
		parts = append(parts, fmt.Sprintf("%.1f Mbps", float64(m.bitrate)/1e6))
	}
	if m.codecs != "" {
		parts = append(parts, m.codecs)
	}
	if len(m.subtitles) > 0 {
		parts = append(parts, fmt.Sprintf("%d subtitles", len(m.subtitles)))
	}
	if len(parts) == 0 {
		return "no stream details"
	}
	return strings.Join(parts, ", ")
}

// put sets every output from what was found: a text not known is "", and
// left out of Metadata (the outputs' values under snake_case keys, numbers
// as numbers, plus the thumbnail's size, the average bitrate and the
// subtitles' default language); Subtitles is a list, empty when there are
// none.
func (m *vidaraMeta) put(c *call) {
	meta := map[string]any{}
	add := func(out, key string, v any) {
		s := ""
		switch x := v.(type) {
		case string:
			s = x
		case float64:
			if x > 0 {
				s = numberText(x)
			}
		}
		if out != "" {
			c.outputs[out] = stringValue(s)
		}
		if s != "" {
			meta[key] = v
		}
	}
	minutes, clock := 0.0, ""
	if m.duration > 0 {
		minutes, clock = float64(durationMinutes(m.duration)), durationText(m.duration)
	}
	add("Video ID", "video_id", m.code)
	add("Title", "title", m.title)
	add("Embed URL", "embed_url", m.embed)
	add("Thumbnail", "thumbnail", m.thumbnail)
	add("Thumbnail URL", "thumbnail_url", m.thumbnailURL)
	add("", "thumbnail_width", float64(m.thumbWidth))
	add("", "thumbnail_height", float64(m.thumbHeight))
	add("Duration", "duration", m.duration)
	add("Duration Minutes", "duration_minutes", minutes)
	add("Duration Text", "duration_text", clock)
	add("Width", "width", float64(m.width))
	add("Height", "height", float64(m.height))
	add("Frame Rate", "frame_rate", m.frameRate)
	add("Bitrate", "bitrate", float64(m.bitrate))
	add("", "average_bitrate", float64(m.averageBitrate))
	add("Codecs", "codecs", m.codecs)
	add("", "default_subtitle", m.subtitleLang)
	subs := m.subtitles
	if subs == nil {
		subs = []any{}
	}
	meta["subtitles"] = subs
	if v, err := structpb.NewValue(subs); err == nil {
		c.outputs["Subtitles"] = v
	} else {
		delete(meta, "subtitles") // a value JSON would not hold
		c.outputs["Subtitles"] = structpb.NewListValue(&structpb.ListValue{})
	}
	if v, err := structpb.NewValue(meta); err == nil {
		c.outputs["Metadata"] = v
	}
}

// durationMinutes is a duration in whole minutes as MovieMov's
// duration_minutes takes it: rounded, and at least 1 (29.5 s is 1 minute,
// 224.84 s 4).
func durationMinutes(sec float64) int { return max(1, int(math.Round(sec/60))) }

// durationText is a duration as a player shows it, to the second: 0:30,
// 3:45, 1:02:03.
func durationText(sec float64) string {
	s := int(math.Round(sec))
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// numberText writes n to the millisecond without trailing zeros: 224.84,
// 30, 23.976.
func numberText(n float64) string {
	return strconv.FormatFloat(math.Round(n*1000)/1000, 'f', -1, 64)
}

// vidaraPicture downloads the thumbnail at link (san_vidara's Thumbnail)
// into the run's folder, with page as the referer, as m's Thumbnail, and
// gives its size ("320x132, 3.8 KB"). A picture that is not there gives
// gone, why, instead; one that is not a JPEG, PNG or WebP, or is over 2 MB,
// is an error.
func vidaraPicture(c *call, vd *san_vidara.Client, m *vidaraMeta, link, page string) (size, gone string, err error) {
	p, err := vd.Thumbnail(c.ctx, link, page)
	switch {
	case errors.Is(err, san_vidara.ErrTooLarge):
		return "", "", fmt.Errorf("the thumbnail %s is over 2 MB, more than MovieMov takes", link)
	case errors.Is(err, san_vidara.ErrNotFound):
		return "", err.Error(), nil
	case err != nil:
		return "", "", err
	}
	data := p.Data
	ext := map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp"}[moviemov.ImageType(data)]
	if ext == "" {
		return "", "", fmt.Errorf("the thumbnail %s is not a JPEG, PNG or WebP picture (%s)", link, http.DetectContentType(data))
	}
	if c.tempDir == nil {
		return "", "", errors.New("this run has no folder of its own for the picture")
	}
	dir, err := c.tempDir()
	if err != nil {
		return "", "", err
	}
	file := filepath.Join(dir, "vidara-"+m.code+ext)
	if err := os.WriteFile(file, data, 0o644); err != nil {
		return "", "", err
	}
	if p.Width > 0 || p.Height > 0 {
		m.thumbWidth, m.thumbHeight = p.Width, p.Height
		size = fmt.Sprintf("%dx%d, ", p.Width, p.Height)
	}
	m.thumbnail = filepath.ToSlash(file)
	return size + sizeText(int64(len(data))), "", nil
}
