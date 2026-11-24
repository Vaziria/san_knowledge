package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/urfave/cli/v3"
	"github.com/wargasipil/hai-tukang/internal/accounts"
	"github.com/wargasipil/hai-tukang/internal/admin"
	"github.com/wargasipil/hai-tukang/internal/db"
	"github.com/wargasipil/hai-tukang/internal/google"
	"github.com/wargasipil/hai-tukang/internal/orders"
	"github.com/wargasipil/hai-tukang/internal/penalties"
	"github.com/wargasipil/hai-tukang/internal/photos"
	"github.com/wargasipil/hai-tukang/internal/push"
	"github.com/wargasipil/hai-tukang/internal/requests"
	"github.com/wargasipil/hai-tukang/internal/rpc"
	"github.com/wargasipil/hai-tukang/internal/stores"
	"github.com/wargasipil/hai-tukang/internal/verify"
	"github.com/wargasipil/hai-tukang/internal/visits"
	"gorm.io/gorm"
)

var (
	listenFlag = &cli.StringFlag{
		Name:    "listen",
		Value:   "127.0.0.1:8087",
		Usage:   "address the API listens on",
		Sources: cli.EnvVars("HAI_TUKANG_ADDR"),
	}
	secureCookiesFlag = &cli.BoolFlag{
		Name:    "secure-cookies",
		Usage:   "mark the session cookie Secure: when the API is served over HTTPS",
		Sources: cli.EnvVars("HAI_TUKANG_SECURE_COOKIES"),
	}
	pushContactFlag = &cli.StringFlag{
		Name:    "push-contact",
		Value:   "mailto:hai-tukang@localhost",
		Usage:   "contact the push services see on each notification (mailto: or https:)",
		Sources: cli.EnvVars("HAI_TUKANG_PUSH_CONTACT"),
	}
	googleClientIDFlag = &cli.StringFlag{
		Name:    "google-client-id",
		Usage:   "Google OAuth client ID (web application) for sign-in with Google; without it, the Google button is hidden",
		Sources: cli.EnvVars("HAI_TUKANG_GOOGLE_CLIENT_ID"),
	}
	photosDirFlag = &cli.StringFlag{
		Name:    "photos-dir",
		Value:   filepath.Join("data", "photos"),
		Usage:   "folder the product photos are kept in, made if missing; back it up with the database",
		Sources: cli.EnvVars("HAI_TUKANG_PHOTOS_DIR"),
	}
)

func serveCommand() *cli.Command {
	return &cli.Command{
		Name:  "serve",
		Usage: "run the API (applies pending migrations first)",
		Flags: []cli.Flag{databaseFlag, listenFlag, secureCookiesFlag, pushContactFlag, googleClientIDFlag, photosDirFlag},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			gdb, err := openMigrated(ctx, cmd.String("database-url"))
			if err != nil {
				return err
			}
			defer db.Close(gdb)
			ln, err := net.Listen("tcp", cmd.String("listen"))
			if err != nil {
				return err
			}
			return serve(ctx, gdb, ln, serverOptions{
				secureCookies:  cmd.Bool("secure-cookies"),
				pushContact:    cmd.String("push-contact"),
				googleClientID: cmd.String("google-client-id"),
				photosDir:      cmd.String("photos-dir"),
			})
		},
	}
}

// openMigrated opens the database and applies pending migrations.
func openMigrated(ctx context.Context, url string) (*gorm.DB, error) {
	gdb, err := openDatabase(ctx, url)
	if err != nil {
		return nil, err
	}
	if err := db.Migrate(ctx, gdb); err != nil {
		db.Close(gdb)
		return nil, err
	}
	return gdb, nil
}

type serverOptions struct {
	secureCookies  bool
	pushContact    string
	googleClientID string
	// googleVerifier checks Google ID tokens; nil is Google's own keys.
	// Tests set it.
	googleVerifier accounts.GoogleVerifier
	// photosDir keeps product photos (photos.Disk).
	photosDir string
}

// serve serves the API on ln until ctx ends, then lets requests in
// flight finish (up to 5 seconds).
func serve(ctx context.Context, gdb *gorm.DB, ln net.Listener, opts serverOptions) error {
	if opts.photosDir == "" {
		return errors.New("serve: no folder for the product photos")
	}
	photosDir, err := filepath.Abs(opts.photosDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(photosDir, 0o755); err != nil {
		return fmt.Errorf("photos folder: %w", err)
	}
	log.Printf("product photos are kept in %s", photosDir)
	photoDisk := photos.Disk{Dir: photosDir}
	// No WhatsApp provider yet: codes go to this log (verify.LogSender).
	log.Print("phone codes are written to this log, not sent: development only")
	codes := verify.NewService(verify.NewPostgresStore(gdb), verify.LogSender{})
	accountService := accounts.NewService(accounts.NewPostgresStore(gdb), codes)
	if opts.googleClientID != "" {
		verifier := opts.googleVerifier
		if verifier == nil {
			verifier = google.New(opts.googleClientID, google.Issuer, google.KeysURL)
		}
		accountService = accountService.WithGoogle(verifier)
	} else {
		log.Print("sign-in with Google is off: set --google-client-id to turn it on")
	}

	// Browser push, signed with VAPID keys made once and kept in the database.
	pushStore := push.NewPostgresStore(gdb)
	kctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	publicKey, privateKey, err := pushStore.Keys(kctx)
	cancel()
	if err != nil {
		return err
	}
	pushService := push.NewService(pushStore, push.WebPushSender{PublicKey: publicKey, PrivateKey: privateKey, Contact: opts.pushContact})
	penaltyService := penalties.NewService(penalties.NewPostgresStore(gdb))
	visitService := visits.NewService(visits.NewPostgresStore(gdb)).
		WithNotifier(push.VisitNotifier{Push: pushService}).
		WithStanding(penaltyService)

	orderService := orders.NewService(orders.NewPostgresStore(gdb)).WithNotifier(push.OrderNotifier{Push: pushService})

	handler := rpc.New(rpc.Deps{
		Accounts:      accountService,
		Requests:      requests.NewService(requests.NewPostgresStore(gdb), accountService).WithStanding(penaltyService),
		Penalties:     penaltyService,
		Admin:         admin.NewService(admin.NewPostgresStore(gdb), penaltyService),
		Stores:        stores.NewService(stores.NewPostgresStore(gdb), photoDisk),
		Photos:        photoDisk,
		Orders:        orderService,
		Visits:        visitService,
		Push:          pushService,
		PushPublicKey: publicKey,
		SecureCookies: opts.secureCookies,

		GoogleClientID: opts.googleClientID,
	})

	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go everyMinute(ctx, visitService, penaltyService, orderService)

	server := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- server.Serve(ln) }()
	log.Printf("Hai Tukang API listening on http://%s", ln.Addr())
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(sctx); err != nil {
		return fmt.Errorf("stop the API: %w", err)
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// everyMinute, until ctx ends, tells customers about visits whose window
// passed 30 minutes ago without an arrival, and applies reported points
// whose 24 hours to dispute have passed.
func everyMinute(ctx context.Context, v *visits.Service, p *penalties.Service, o *orders.Service) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		if err := v.NotifyOverdue(tctx); err != nil {
			log.Printf("overdue visits: %v", err)
		}
		if err := p.ProcessDue(tctx); err != nil {
			log.Printf("penalty points: %v", err)
		}
		// Unanswered orders expire; handed over a week ago, received.
		if err := o.ProcessDue(tctx); err != nil {
			log.Printf("orders: %v", err)
		}
		cancel()
	}
}
