package san_moviemov

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/textproto"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// File is a file to upload.
type File struct {
	Name string
	Data []byte
}

// Movie is what a create or an update sends: Fields by the API's names
// (title, embed_url, ...), each a string, an int, a bool, a []string or nil
// (JSON null), and Thumbnail, a file, which makes it a multipart request.
type Movie struct {
	Fields    map[string]any
	Thumbnail *File
}

// body is m as JSON, or as multipart with its thumbnail: a list's items as
// name[] (PHP reads them as an array, so a comma in a category stays), an
// empty list as an empty value (which the site reads as none), a bool as 1
// or 0.
func (m Movie) body() body {
	if m.Thumbnail == nil {
		return jsonOf(m.Fields)
	}
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	names := make([]string, 0, len(m.Fields))
	for name := range m.Fields {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		var err error
		switch v := m.Fields[name].(type) {
		case nil:
			err = w.WriteField(name, "")
		case string:
			err = w.WriteField(name, v)
		case int:
			err = w.WriteField(name, strconv.Itoa(v))
		case bool:
			err = w.WriteField(name, map[bool]string{true: "1", false: "0"}[v])
		case []string:
			if len(v) == 0 {
				err = w.WriteField(name, "")
			}
			for _, item := range v {
				if err == nil {
					err = w.WriteField(name+"[]", item)
				}
			}
		default:
			err = fmt.Errorf("field %s: %T cannot go in a form", name, v)
		}
		if err != nil {
			return body{err: err}
		}
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="thumbnail"; filename=%q`, path.Base(m.Thumbnail.Name)))
	h.Set("Content-Type", ImageType(m.Thumbnail.Data))
	part, err := w.CreatePart(h)
	if err != nil {
		return body{err: err}
	}
	if _, err := part.Write(m.Thumbnail.Data); err != nil {
		return body{err: err}
	}
	if err := w.Close(); err != nil {
		return body{err: err}
	}
	return body{contentType: w.FormDataContentType(), data: b.Bytes()}
}

// ImageType is the picture's MIME type by its first bytes: image/jpeg,
// image/png or image/webp, the ones the site takes, else "".
func ImageType(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return "image/jpeg"
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}

// slugText is a slug as the site makes them (alpha_dash).
var slugText = regexp.MustCompile(`^[\pL\pM\pN_-]+$`)

// Slug reads a movie as people give it: its slug (night-train), or its
// page's link (https://moviemov.id/movies/night-train, /en/movies/...,
// with a query or #), and returns the slug.
func Slug(s string) (string, error) {
	raw := strings.TrimSpace(s)
	slug := raw
	if i := strings.Index(slug, "/movies/"); i >= 0 {
		slug = slug[i+len("/movies/"):]
	}
	if i := strings.IndexAny(slug, "?#"); i >= 0 {
		slug = slug[:i]
	}
	slug = strings.Trim(slug, "/")
	if u, err := url.PathUnescape(slug); err == nil {
		slug = u
	}
	if !slugText.MatchString(slug) {
		return "", fmt.Errorf("%q is not a movie: give its slug, such as night-train, or its page's link", raw)
	}
	return slug, nil
}
