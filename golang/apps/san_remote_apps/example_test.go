package san_remote_apps_test

import (
	"context"
	"errors"
	"log"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/wargasipil/san_remote_apps"
	mediumv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/medium/v1"
	threadsv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/threads/v1"
)

// Schedule a Threads post through the Chrome attached to the bridge, and
// tell a refusal from a failure. (Compiled, not run: it needs a browser.)
func ExampleNewClient() {
	ctx := context.Background()
	sr := san_remote_apps.NewClient("http://127.0.0.1:7478", san_remote_apps.WithBrowser("Chrome"), san_remote_apps.WithTimeout(5*time.Minute))

	_, err := sr.Threads().SchedulePost(ctx, &threadsv1.SchedulePostRequest{
		Markdown: "Hello from Go",
		At:       timestamppb.New(time.Now().Add(24 * time.Hour)),
	})
	switch {
	case errors.Is(err, san_remote_apps.ErrNotSignedIn):
		log.Print("sign in to Threads in that Chrome")
	case errors.Is(err, san_remote_apps.ErrRefused):
		log.Printf("refused: %s", san_remote_apps.Reason(err))
	case err != nil:
		log.Fatal(err)
	}

	scheduled, err := sr.Medium().ListScheduled(ctx, &mediumv1.ListScheduledRequest{})
	if err != nil {
		log.Fatal(err)
	}
	log.Print(len(scheduled.GetStories()))
}
