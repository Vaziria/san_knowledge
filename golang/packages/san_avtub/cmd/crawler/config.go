package main

import (
	"github.com/wargasipil/san_config"
	mm "github.com/wargasipil/san_moviemov"
	"github.com/wargasipil/san_remote"
)

// CrawlerConfig is layered by san_config: the defaults below, then ./crawler.yaml (optional),
// then the environment (CRAWLER_<env tag>, e.g. CRAWLER_INDEX_DIR), each overriding only what
// it sets.
type CrawlerConfig struct {
	SiteEnpoint SiteEnpoint `env:"SITE_ENDPOINT" yaml:"site_endpoint"` // base64 of the host
	IndexDir    string      `env:"INDEX_DIR"     yaml:"index_dir"`
	BaseVideos  string      `env:"BASE_VIDEOS"     yaml:"base_videos"`

	// RemoteURL is the `san_remote api` that downloads Vidara videos in the browser;
	// RemoteBrowser names the browser ("" = the only one attached).
	RemoteURL     string `env:"REMOTE_URL"     yaml:"remote_url"`
	RemoteBrowser string `env:"REMOTE_BROWSER" yaml:"remote_browser"`

	// MovieMov is the new site the movies are posted to.
	MovieMov MovieMovConfig `yaml:"moviemov"`
}

// MovieMovConfig is the new site's admin API and an admin's login (CRAWLER_MOVIEMOV_*, or
// moviemov: in crawler.yaml). Email and Password are secrets: keep them in the environment
// or an untracked crawler.yaml.
type MovieMovConfig struct {
	Base     string `env:"MOVIEMOV_BASE"     yaml:"base"`
	Email    string `env:"MOVIEMOV_EMAIL"    yaml:"email"`
	Password string `env:"MOVIEMOV_PASSWORD" yaml:"password"`
}

func NewCrawlerConfig() (*CrawlerConfig, error) {
	configPath := "./crawler.yaml"

	cfg := CrawlerConfig{
		SiteEnpoint: "YXZ0dWIuY3g=",
		IndexDir:    "D:/tmp/avtub/data",
		BaseVideos:  "D:/tmp/avtub/video",
		RemoteURL:   san_remote.DefaultURL,
		MovieMov: MovieMovConfig{
			Base: mm.DefaultBase,
		},
	}

	err := san_config.NewConfiguration(&cfg,
		san_config.NewOptionalYamlSecretProvider(configPath),
		san_config.NewEnvSecretProvider("CRAWLER_"),
	)
	if err != nil {
		// cfg is partially written on error: unusable.
		return nil, err
	}

	return &cfg, nil
}
