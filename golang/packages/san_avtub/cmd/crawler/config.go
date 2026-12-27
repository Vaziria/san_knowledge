package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/wargasipil/san_ascii"
	"github.com/wargasipil/san_avtub"
	"github.com/wargasipil/san_config"
	mm "github.com/wargasipil/san_moviemov"
	"github.com/wargasipil/san_remote_apps"
	"github.com/wargasipil/san_remote_apps/sites/x"
)

// CrawlerConfig is layered by san_config: the defaults below, then ./crawler.yaml (optional),
// then the environment (CRAWLER_<env tag>, e.g. CRAWLER_INDEX_DIR), each overriding only what
// it sets.
type CrawlerConfig struct {
	SiteEnpoint SiteEnpoint `env:"SITE_ENDPOINT" yaml:"site_endpoint"` // base64 of the host
	IndexDir    string      `env:"INDEX_DIR"     yaml:"index_dir"`
	BaseVideos  string      `env:"BASE_VIDEOS"     yaml:"base_videos"`

	// RemoteURL is the `san_remote_apps api` that downloads Vidara videos in the browser;
	// RemoteBrowser names the browser ("" = the only one attached).
	RemoteURL     string `env:"REMOTE_URL"     yaml:"remote_url"`
	RemoteBrowser string `env:"REMOTE_BROWSER" yaml:"remote_browser"`

	// MovieMov is the new site the movies are posted to.
	MovieMov MovieMovConfig `yaml:"moviemov"`

	// X is the ASCII clip posted on X before the MovieMov post (XStep).
	X XConfig `yaml:"x"`

	// PendingEvery is how often the uploaded videos not posted yet are checked (and posted
	// once Vidara's thumbnail is there), in their own goroutine beside the sitemap passes.
	PendingEvery time.Duration `env:"PENDING_EVERY" yaml:"pending_every"`
}

// DefaultPendingEvery is the pending check's default interval (the user, 2026-12-27: "check
// every 3 minute").
const DefaultPendingEvery = 3 * time.Minute

// MovieMovConfig is the new site's admin API and an admin's login (CRAWLER_MOVIEMOV_*, or
// moviemov: in crawler.yaml). Email and Password are secrets: keep them in the environment
// or an untracked crawler.yaml.
type MovieMovConfig struct {
	Base     string `env:"MOVIEMOV_BASE"     yaml:"base"`
	Email    string `env:"MOVIEMOV_EMAIL"    yaml:"email"`
	Password string `env:"MOVIEMOV_PASSWORD" yaml:"password"`
}

// XConfig is the X step (CRAWLER_X_*, or x: in crawler.yaml). It runs only when Enabled
// and Caption is set (the user, 2026-12-03: "4 I'll set later in config").
type XConfig struct {
	Enabled bool `env:"X_ENABLED" yaml:"enabled"`

	// Caption is the post's text, a template: {title}, {tags} (as #hashtags), {vidara} (the
	// Vidara link) and {style} are filled in. Cut to X's 280 (tags dropped first, then the
	// title shortened).
	Caption string `env:"X_CAPTION" yaml:"caption"`

	// ClipSeconds is the clip's length; a random part that long is taken (the whole video
	// when shorter). X takes up to 140 s.
	ClipSeconds float64 `env:"X_CLIP_SECONDS" yaml:"clip_seconds"`

	// Styles are the looks one is picked from at random for each video. In crawler.yaml a
	// list of {name, color, charset, cols, bg} or "name=... color=..." lines; in the
	// environment, "key=value ..." items separated by commas.
	Styles []san_ascii.Style `env:"X_STYLES" yaml:"styles"`

	// The clip's encoding: its longer side in pixels (0 = the source's), x264 CRF and
	// preset, frame rate (0 = the source's).
	MaxSide int     `env:"X_MAX_SIDE" yaml:"max_side"`
	CRF     int     `env:"X_CRF"      yaml:"crf"`
	Preset  string  `env:"X_PRESET"   yaml:"preset"`
	FPS     float64 `env:"X_FPS"      yaml:"fps"`

	// Lead is how far ahead the post is scheduled: San Remote's api only schedules, and X
	// wants 10 minutes at least, so this is the nearest X allows.
	Lead time.Duration `env:"X_LEAD" yaml:"lead"`

	// MaxAttempts is how many runs try a failed post before it is given up.
	MaxAttempts int `env:"X_MAX_ATTEMPTS" yaml:"max_attempts"`

	// IndexDir is the X state's index, a file prefix ("" = index_dir + "-x"); ClipDir is
	// where clips wait to be posted ("" = base_videos/x).
	IndexDir string `env:"X_INDEX_DIR" yaml:"index_dir"`
	ClipDir  string `env:"X_CLIP_DIR"  yaml:"clip_dir"`
}

// On says whether the X step runs: enabled, with a caption.
func (c XConfig) On() bool {
	return c.Enabled && strings.TrimSpace(c.Caption) != ""
}

// DefaultXStyles are the looks San liked (the user, 2026-12-03: "2 random choose").
func DefaultXStyles() []san_ascii.Style {
	bg := 0.6

	return []san_ascii.Style{
		{Name: "green", Color: san_ascii.ColorGreen, Charset: "standard"},
		{Name: "amber-blocks", Color: san_ascii.ColorAmber, Charset: "blocks", Cols: 120},
		{Name: "mono-dots", Color: san_ascii.ColorMono, Charset: "dots", Cols: 200},
		{Name: "color-dense", Color: san_ascii.ColorFull, Charset: "dense", Cols: 240},
		{Name: "green-binary", Color: san_ascii.ColorGreen, Charset: "binary", Cols: 140},
		{Name: "color-blocks", Color: san_ascii.ColorFull, Charset: "blocks", Cols: 90, Background: &bg},
	}
}

// DefaultXConfig is the X step's defaults: off.
func DefaultXConfig() XConfig {
	return XConfig{
		ClipSeconds: 20,
		Styles:      DefaultXStyles(),
		MaxSide:     1280,
		CRF:         23,
		Preset:      "medium",
		FPS:         30,
		Lead:        11 * time.Minute,
		MaxAttempts: 3,
	}
}

// finish fills the folders left empty from the main ones and checks the X step's settings
// when it is on.
func (c *XConfig) finish(indexDir, baseVideos string) error {
	if c.IndexDir == "" {
		c.IndexDir = indexDir + "-x"
	}
	if c.ClipDir == "" {
		c.ClipDir = filepath.Join(baseVideos, "x")
	}

	if !c.On() {
		return nil
	}

	switch {
	case c.ClipSeconds <= 0 || c.ClipSeconds > san_avtub.XMaxSeconds:
		return fmt.Errorf("x.clip_seconds %g: give 1 to %d (X's longest video)", c.ClipSeconds, san_avtub.XMaxSeconds)
	case len(c.Styles) == 0:
		return fmt.Errorf("x.styles: give one style at least")
	case c.Lead < x.MinLead:
		return fmt.Errorf("x.lead %s: X wants %s at least", c.Lead, x.MinLead)
	case c.MaxAttempts < 1:
		return fmt.Errorf("x.max_attempts %d: give 1 at least", c.MaxAttempts)
	}

	for i, st := range c.Styles {
		if _, err := st.Options(); err != nil {
			return fmt.Errorf("x.styles[%d]: %w", i, err)
		}
	}

	return nil
}

func NewCrawlerConfig() (*CrawlerConfig, error) {
	configPath := "./crawler.yaml"

	cfg := CrawlerConfig{
		SiteEnpoint: "YXZ0dWIuY3g=",
		IndexDir:    "D:/tmp/avtub/data",
		BaseVideos:  "D:/tmp/avtub/video",
		RemoteURL:   san_remote_apps.DefaultURL,
		MovieMov: MovieMovConfig{
			Base: mm.DefaultBase,
		},
		X:            DefaultXConfig(),
		PendingEvery: DefaultPendingEvery,
	}

	err := san_config.NewConfiguration(&cfg,
		san_config.NewOptionalYamlSecretProvider(configPath),
		san_config.NewEnvSecretProvider("CRAWLER_"),
	)
	if err != nil {
		// cfg is partially written on error: unusable.
		return nil, err
	}

	if cfg.PendingEvery <= 0 {
		return nil, fmt.Errorf("pending_every %s: give a positive interval, e.g. 3m", cfg.PendingEvery)
	}

	err = cfg.X.finish(cfg.IndexDir, cfg.BaseVideos)
	if err != nil {
		return nil, err
	}

	return &cfg, nil
}
