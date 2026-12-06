package score

import (
	"archive/zip"
	"bytes"
	"time"
)

// MXL writes the score as compressed MusicXML (.mxl): a zip holding the
// MusicXML file and META-INF/container.xml, which names it, with the
// "mimetype" entry first and uncompressed as the MusicXML 4.0 standard asks.
// Some programs and sites take only this form.
func (sc Score) MXL(title string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	modified := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) // the same bytes for the same score
	add := func(name string, method uint16, data []byte) {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: method, Modified: modified})
		if err == nil {
			_, err = w.Write(data)
		}
		if err != nil {
			panic(err) // writing to memory does not fail
		}
	}
	add("mimetype", zip.Store, []byte("application/vnd.recordare.musicxml"))
	add("META-INF/container.xml", zip.Deflate, []byte(`<?xml version="1.0" encoding="UTF-8"?>
<container>
  <rootfiles>
    <rootfile full-path="score.musicxml" media-type="application/vnd.recordare.musicxml+xml"/>
  </rootfiles>
</container>
`))
	add("score.musicxml", zip.Deflate, sc.MusicXML(title))
	if err := zw.Close(); err != nil {
		panic(err)
	}
	return buf.Bytes()
}
