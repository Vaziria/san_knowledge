package san_remote_test

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"connectrpc.com/connect"

	"github.com/wargasipil/san_remote"
	mediumv1 "github.com/wargasipil/san_remote/gen/san/remote/medium/v1"
	threadsv1 "github.com/wargasipil/san_remote/gen/san/remote/threads/v1"
	workertestv1 "github.com/wargasipil/san_remote/gen/san/remote/workertest/v1"
	"github.com/wargasipil/san_remote/gen/san/remote/workertest/v1/workertestv1connect"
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

// Call a worker service, a Connect service the San Remote extension serves
// in its service worker, through the hub, for tab 123 of the browser named
// Chrome. WorkerTestService stands in for your own service. (Compiled, not
// run: it needs a browser.)
func ExampleWorker() {
	ctx := san_remote.WithTarget(context.Background(), san_remote.Target{Browser: "Chrome", Tab: 123})

	// "" is DefaultHubURL, http://127.0.0.1:7476; with the hub mounted under a
	// prefix on your own server, pass it with the prefix.
	client := san_remote.Worker("", workertestv1connect.NewWorkerTestServiceClient)

	res, err := client.Echo(ctx, connect.NewRequest(&workertestv1.EchoRequest{Text: "hi"}))
	switch connect.CodeOf(err) {
	case connect.CodeUnimplemented:
		log.Fatal("the extension does not serve it: rebuild and Reload it")
	case connect.CodeUnavailable:
		log.Fatal("no browser, or it went away: is the extension attached?")
	}
	if err != nil {
		log.Fatal(err)
	}
	log.Print(res.Msg.GetText(), res.Msg.GetTab())
}

// The same with the generated constructor itself: wrap the HTTP client
// with san_remote.HTTPClient so the context's target goes along.
func ExampleHTTPClient() {
	client := workertestv1connect.NewWorkerTestServiceClient(san_remote.HTTPClient(http.DefaultClient), "http://127.0.0.1:7476")

	ctx := san_remote.WithTarget(context.Background(), san_remote.Target{Tab: 123})
	st, err := client.Count(ctx, connect.NewRequest(&workertestv1.CountRequest{To: 3}))
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()
	for st.Receive() {
		log.Print(st.Msg().GetNumber())
	}
	if err := st.Err(); err != nil {
		log.Fatal(err)
	}
}
