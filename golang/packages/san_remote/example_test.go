package san_remote_test

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/wargasipil/san_remote"
	mediumv1 "github.com/wargasipil/san_remote/gen/san/remote/medium/v1"
	threadsv1 "github.com/wargasipil/san_remote/gen/san/remote/threads/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Schedule a Threads post through the Chrome attached to san_remote, and
// tell a refusal from a failure. (Compiled, not run: it needs a browser.)
func ExampleNewClient() {
	ctx := context.Background()
	sr := san_remote.NewClient("http://127.0.0.1:7478", san_remote.WithBrowser("Chrome"), san_remote.WithTimeout(5*time.Minute))

	_, err := sr.Threads().SchedulePost(ctx, &threadsv1.SchedulePostRequest{
		Markdown: "Hello from Go",
		At:       timestamppb.New(time.Now().Add(24 * time.Hour)),
	})
	switch {
	case errors.Is(err, san_remote.ErrNotSignedIn):
		log.Print("sign in to Threads in that Chrome")
	case errors.Is(err, san_remote.ErrRefused):
		log.Printf("refused: %s", san_remote.Reason(err))
	case err != nil:
		log.Fatal(err)
	}

	scheduled, err := sr.Medium().ListScheduled(ctx, &mediumv1.ListScheduledRequest{})
	if err != nil {
		log.Fatal(err)
	}
	log.Print(len(scheduled.GetStories()))
}
