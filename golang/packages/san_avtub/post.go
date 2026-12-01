package san_avtub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	mm "github.com/wargasipil/san_moviemov"
)

type PostHandler func(ctx context.Context, res *Resource) error

// MovieMov's limits (php/apps/web_movie/docs/API.md, POST /movies), in characters: over
// them is a 422, which would stop the crawl, so a title and tags are cut to fit.
const (
	movieTitleMax = 255
	movieTagsMax  = 20
	movieTagMax   = 50
)

// NewMovieMovPostHandler posts res on MovieMov, live at once (published): res's title,
// tags and thumbnail (VidaraUploadedThumbnail, when set), with its Vidara upload as the
// player (MovieMov turns https://vidara.to/v/<code> into the player's /e/<code>).
// res.MovieMovLink is then the movie's page. A res already posted is left alone.
func NewMovieMovPostHandler(
	client *mm.Client,
) PostHandler {
	return func(ctx context.Context, res *Resource) error {
		if res.MovieMovLink != "" {
			return nil
		}

		if res.VidaraUploadedLink == "" {
			return errors.New("moviemov post: not uploaded to vidara yet")
		}

		low := strings.ToLower(res.Title)
		lows := strings.Split(low, " ")

		res.Tags = append(res.Tags, lows...)

		fields := map[string]any{
			"title":     clip(res.Title, movieTitleMax),
			"embed_url": res.VidaraUploadedLink,
			"tags":      movieTags(res.Tags),
			"status":    "published",
		}

		// Only when known: MovieMov takes an http(s) image link here, so "" would be refused.
		if res.VidaraUploadedThumbnail != "" {
			fields["thumbnail_url"] = res.VidaraUploadedThumbnail
		}

		raw, err := client.CreateMovie(ctx, mm.Movie{Fields: fields})
		if err != nil {
			return fmt.Errorf("moviemov post %q: %w", res.Title, err)
		}

		var movie struct {
			Slug string `json:"slug"`
			URL  string `json:"url"`
		}

		err = json.Unmarshal(raw, &movie)
		if err != nil {
			return fmt.Errorf("moviemov post %q: reading the movie it made: %w", res.Title, err)
		}

		res.MovieMovLink = movie.URL
		if res.MovieMovLink == "" {
			res.MovieMovLink = movie.Slug
		}

		return nil
	}
}

// movieTags are tags as MovieMov takes them: trimmed, no empty ones, each cut to
// movieTagMax characters, at most movieTagsMax.
func movieTags(tags []string) []string {
	out := []string{}

	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}

		out = append(out, clip(tag, movieTagMax))
		if len(out) == movieTagsMax {
			break
		}
	}

	return out
}

// clip cuts s to at most n characters (runes, as MovieMov counts them).
func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}

	return strings.TrimSpace(string(r[:n]))
}
