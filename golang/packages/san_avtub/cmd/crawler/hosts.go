package main

import (
	"github.com/wargasipil/san_byse"
	"github.com/wargasipil/san_dood"
	"github.com/wargasipil/san_vidhide"
)

// NewDoodClient downloads DoodStream videos (doodstream.com embeds) over plain HTTP.
func NewDoodClient() *san_dood.Client {
	return san_dood.New()
}

// NewByseClient downloads Byse videos (ystream.id embeds) over plain HTTP.
func NewByseClient() *san_byse.Client {
	return san_byse.New()
}

// NewVidHideClient downloads VidHide videos (vstream.id embeds) over plain HTTP.
func NewVidHideClient() *san_vidhide.Client {
	return san_vidhide.New()
}
