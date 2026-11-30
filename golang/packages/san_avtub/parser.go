package san_avtub

import (
	"context"
	"fmt"
	"hash/crc64"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/antchfx/htmlquery"
)

type Resource struct {
	ID                      string // ResourceID of Link
	Link                    string
	EmbedLink               *url.URL
	Tags                    []string
	Title                   string
	LocalPath               string
	VidaraUploadedLink      string
	VidaraUploadedThumbnail string
	MovieMovLink            string // the movie's page on MovieMov, once posted
}

var crcTable = crc64.MakeTable(crc64.ECMA)

// ResourceID is the CRC-64 (ECMA) of the post's link, as 16 hex digits. 64 bits rather than
// 32: with ~220k posts a CRC-32 would give a few collisions, i.e. two videos sharing one file.
func ResourceID(link string) string {
	return fmt.Sprintf("%016x", crc64.Checksum([]byte(link), crcTable))
}

// SavePath is where the video goes: base/<ID>.mp4. It takes no lock, so it can be called
// while the downloader holds r's lock.
func (r *Resource) SavePath(base string) string {
	return filepath.Join(base, r.ID+".mp4")
}

func GetResource(ctx context.Context, link string) (*Resource, error) {

	var source Resource
	source.Link = link
	source.ID = ResourceID(link)

	// Retries a 5xx, a 429 or no answer with backoff; another status is an error, not a
	// page to parse.
	res, err := GetWithRetry(ctx, link)
	if err != nil {
		return &source, err
	}
	defer res.Body.Close()

	doc, err := htmlquery.Parse(res.Body)
	if err != nil {
		return &source, err
	}

	// get tittle
	node := htmlquery.FindOne(doc, "//h1/text()")
	if node == nil {
		return &source, fmt.Errorf("%s has no title", link)
	}
	source.Title = strings.TrimSpace(node.Data)

	tags := []string{}
	nodes := htmlquery.Find(doc, `//div[@class="tags-list"]/a/text()`)
	for _, node := range nodes {
		tags = append(tags, strings.Trim(node.Data, " "))
	}

	source.Tags = tags

	nodes = htmlquery.Find(doc, "//iframe")

	for _, node := range nodes {
		src := strings.TrimSpace(htmlquery.SelectAttr(node, "src"))
		if src == "" {
			continue
		}

		// Relative to the page (after redirects), so "//host/e/x" and "/e/x" become absolute.
		embed, err := res.Request.URL.Parse(src)
		if err != nil {
			return &source, fmt.Errorf("%s: iframe src %q: %w", link, src, err)
		}

		source.EmbedLink = embed
	}

	if source.EmbedLink == nil {
		return &source, fmt.Errorf("%s dont contain source iframe", link)
	}

	return &source, nil
}
