package main

import (
	"github.com/wargasipil/san_byse"
	"github.com/wargasipil/san_vidhide"
)

// NewByseClient downloads Byse videos (ystream.id embeds) over plain HTTP.
func NewByseClient() *san_byse.Client {
	return san_byse.New()
}

// NewVidHideClient downloads VidHide videos (vstream.id embeds) over plain HTTP.
func NewVidHideClient() *san_vidhide.Client {
	return san_vidhide.New()
}
