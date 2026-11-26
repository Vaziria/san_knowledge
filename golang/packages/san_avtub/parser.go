package san_avtub

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/antchfx/htmlquery"
)

type Resource struct {
	EmbedLink string
	Tags      []string
	Title     string
}

func GetResource(link string) (*Resource, error) {

	var source Resource
	res, err := http.Get(link)
	if err != nil {
		return &source, err
	}

	doc, err := htmlquery.Parse(res.Body)
	if err != nil {
		return &source, err
	}

	// get tittle
	node := htmlquery.FindOne(doc, "//h1/text()")
	if node == nil {
		slog.Info(link)
	}
	source.Title = node.Data

	tags := []string{}
	nodes := htmlquery.Find(doc, `//div[@class="tags-list"]/a/text()`)
	for _, node := range nodes {
		tags = append(tags, strings.Trim(node.Data, " "))
	}

	source.Tags = tags

	nodes = htmlquery.Find(doc, "//iframe")

	for _, node := range nodes {
		source.EmbedLink = htmlquery.SelectAttr(node, "src")

	}

	if source.EmbedLink == "" {
		return &source, fmt.Errorf("%s dont contain source iframe", link)
	}

	return &source, nil
}
