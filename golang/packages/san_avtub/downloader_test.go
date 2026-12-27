package san_avtub

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultEmbedVideoDownloaderSupportsVidaraDomains(t *testing.T) {
	for _, host := range []string{"vidara.to", "vidara.so"} {
		t.Run(host, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "already-downloaded.mp4")
			if err := os.WriteFile(path, []byte("video"), 0o600); err != nil {
				t.Fatal(err)
			}
			link, err := url.Parse("https://" + host + "/e/test-code")
			if err != nil {
				t.Fatal(err)
			}
			res := &Resource{EmbedLink: link}

			err = NewDefaultEmbedVideoDowloader(nil, nil, nil, nil, nil)(context.Background(), res, path)
			if err != nil {
				t.Fatalf("download existing Vidara video: %v", err)
			}
			want, err := filepath.Abs(path)
			if err != nil {
				t.Fatal(err)
			}
			if res.LocalPath != want {
				t.Fatalf("LocalPath = %q, want %q", res.LocalPath, want)
			}
		})
	}
}
