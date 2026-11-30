package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/wargasipil/san_avtub"
)

const progressWidth = 30

// NewProgressHandler draws each download's and upload's progress on stderr, one line per
// stage redrawn in place:
//
//	1a22f80be801361f download [=============>                ]  45.0%
//	1a22f80be801361f upload   [=====>                        ]  18.3%
//
// The line starts with the video's ID, as in its file name. Only on a terminal: written to a
// file or a pipe, the redraws would be noise, and the log lines say the same.
func NewProgressHandler() san_avtub.ProgressHandler {
	fi, err := os.Stderr.Stat()
	terminal := err == nil && fi.Mode()&os.ModeCharDevice != 0

	return func(res *san_avtub.Resource, stage string, percent float64, done bool) {
		if !terminal {
			return
		}

		filled := int(percent / 100 * progressWidth)
		filled = min(max(filled, 0), progressWidth)

		bar := strings.Repeat("=", filled)
		if filled < progressWidth {
			bar += ">" + strings.Repeat(" ", progressWidth-filled-1)
		}

		fmt.Fprintf(os.Stderr, "\r%s %-8s [%s] %5.1f%%", res.ID, stage, bar, percent)
		if done {
			fmt.Fprintln(os.Stderr)
		}
	}
}
