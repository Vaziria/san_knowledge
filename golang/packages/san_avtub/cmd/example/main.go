package main

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/antchfx/htmlquery"
	"github.com/wargasipil/san_btree"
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

func GetSitemapPosts(end SiteEnpoint) error {
	link := end.Sitemap()

	res, err := http.Get(link)
	if err != nil {
		return err
	}

	var urlSet URLSet
	err = xml.NewDecoder(res.Body).Decode(&urlSet)
	if err != nil {
		return err
	}

	for _, link := range urlSet.URLs {
		dd, err := GetSource(link.Loc)
		if err != nil {
			slog.Info("asdasd", "err", err)
			continue
		}
		slog.Info("asdasd", "link", dd)
	}

	return err
}

// 222730

type GuestPageIterator struct {
}

func NewGuestPageIterator() *GuestPageIterator {
	return &GuestPageIterator{}
}

func (it *GuestPageIterator) Iterate(ctx context.Context, handler func(page int) error) error {
	return nil

}

func GetSource(link string) (string, error) {

	var source string
	res, err := http.Get(link)
	if err != nil {
		return source, err
	}

	doc, err := htmlquery.Parse(res.Body)
	if err != nil {
		return source, err
	}

	nodes := htmlquery.Find(doc, "//iframe")

	for _, node := range nodes {
		source = htmlquery.SelectAttr(node, "src")

	}

	if source == "" {
		return source, fmt.Errorf("%s dont contain source iframe", link)
	}

	return source, nil
}

func main() {
	// ctx := context.Background()

	const endpoint SiteEnpoint = "YXZ0dWIuY3g="

	GetSitemapPosts(endpoint)

	idx, err := san_btree.NewIndex[int, string]("D:/tmp/kw")
	if err != nil {
		panic(err)
	}
	defer idx.Close()

	idx.Put()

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
