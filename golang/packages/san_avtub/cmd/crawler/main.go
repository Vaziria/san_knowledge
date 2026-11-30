package main

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/urfave/cli/v3"
	"github.com/wargasipil/san_avtub"
)

type SiteEnpoint string

func (s SiteEnpoint) Host() string {
	end, err := base64.StdEncoding.DecodeString(string(s))
	if err != nil {
		panic(err)
	}

	return string(end)
}

func (s SiteEnpoint) Sitemap() string {
	return fmt.Sprintf("https://%s/sitemap.xml", s.Host())
}

func (s SiteEnpoint) Post(id int, perma string) string {
	return fmt.Sprintf(
		"https://%s/%d/%s",
		s.Host(),
		id,
		perma,
	)
}

type SitemapPost struct {
	ID        uint
	Link      string
	Permalink string
}

func GetSitemapPosts(ctx context.Context, end SiteEnpoint, handler func(link SitemapPost) error) error {
	link := end.Sitemap()

	// Retries a 5xx, a 429 or no answer with backoff; another status is an error, not a
	// page to decode.
	res, err := san_avtub.GetWithRetry(ctx, link)
	if err != nil {
		return fmt.Errorf("sitemap: %w", err)
	}
	defer res.Body.Close()

	var urlSet URLSet
	err = xml.NewDecoder(res.Body).Decode(&urlSet)
	if err != nil {
		return err
	}

	extract := func(path string) (uint, string, error) {
		paths := strings.Split(path, "/")
		if len(path) < 3 {
			return 0, "", fmt.Errorf("path %s cannot extract", path)
		}

		id, err := strconv.ParseUint(paths[1], 10, 64)
		if err != nil {
			return 0, "", err
		}

		return uint(id), paths[2], nil
	}

Parent:
	for _, link := range urlSet.URLs {
		uri, _ := url.Parse(link.Loc)

		id, perma, err := extract(uri.Path)
		if err != nil {
			slog.Error(err.Error())
			continue
		}

		select {
		case <-ctx.Done():
			break Parent
		default:
			err = handler(SitemapPost{
				ID:        id,
				Link:      link.Loc,
				Permalink: perma,
			})
			if err != nil {
				return err
			}
		}

	}

	return err
}

// 222730

func main() {
	ctx := context.Background()

	app, cleanup, err := InitializeApp(ctx)
	if err != nil {
		slog.Error("init", "err", err)
		os.Exit(1)
	}

	err = (*cli.Command)(app).Run(ctx, os.Args)
	cleanup() // before os.Exit, which skips defers
	if err != nil {
		slog.Error("run", "err", err)
		os.Exit(1)
	}

	// gen := NewGuestPageIterator()
	// gen.Iterate(ctx, func(page int) error {
	// 	link := endpoint.Post(page, "asdasd-asdasd")

	// 	source, err := GetSource(link)

	// 	slog.Info("main", "src", source, "err", err)

	// 	return err
	// })

	// var urlSet URLSet
	// err = xml.NewDecoder(res.Body).Decode(&urlSet)
	// if err != nil {
	// 	panic(err)
	// }

	// slog.Info("urlset", "count", len(urlSet.URLs))

}

// SitemapIndex represents a <sitemapindex> containing links to other sitemaps
type SitemapIndex struct {
	XMLName  xml.Name       `xml:"sitemapindex"`
	Sitemaps []SitemapEntry `xml:"sitemap"`
}

type SitemapEntry struct {
	Loc     string `xml:"loc"`
	LastMod string `xml:"lastmod"`
}

// URLSet represents a standard <urlset> containing actual page URLs
type URLSet struct {
	XMLName xml.Name   `xml:"urlset"`
	URLs    []URLEntry `xml:"url"`
}

type URLEntry struct {
	Loc        string  `xml:"loc"`
	LastMod    string  `xml:"lastmod"`
	ChangeFreq string  `xml:"changefreq"`
	Priority   float64 `xml:"priority"`
}
