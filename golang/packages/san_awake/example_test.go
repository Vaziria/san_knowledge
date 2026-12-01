package san_awake_test

import (
	"errors"
	"log"
	"os/exec"

	"github.com/wargasipil/san_awake"
)

// Keep the computer awake while a long command runs. An error from Hold
// is not fatal: the job still runs, the computer may just sleep meanwhile.
func ExampleHold() {
	release, err := san_awake.Hold("Building the tower")
	if errors.Is(err, san_awake.ErrUnsupported) {
		log.Print("this system cannot be kept awake; running anyway")
	} else if err != nil {
		log.Printf("keep awake: %v; running anyway", err)
	}
	defer release() // never nil, so safe even after an error

	if err := exec.Command("go", "build", "./...").Run(); err != nil {
		log.Fatal(err)
	}
}

// Look again at what may have changed while the computer slept, such as
// open connections or a schedule that missed its time.
func ExampleOnWake() {
	stop := san_awake.OnWake(func() {
		log.Print("woke from sleep; reconnecting")
	})
	defer stop()

	select {} // the program's own work
}
