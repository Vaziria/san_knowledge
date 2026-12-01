# San Awake

Keeps the computer from going to sleep while a job has to finish (a long
build, a sync, a download), and tells a program when the computer has woken
from sleep, so it can check what changed meanwhile.

- Module: `github.com/wargasipil/san_awake` (Go 1.26), package `san_awake`.
- Holds on Windows, macOS, Linux and the BSDs that run logind. OnWake works
  everywhere.
- Origin: `kit/awake` of [imclaren/vero](https://github.com/imclaren/vero)
  (branch `main`, 2026-10-12), MIT licensed. Its license is kept in
  [`LICENSE`](LICENSE). Changes here: the package name, import path and
  error prefix, the name logind shows (`san_awake`), doc comments, the
  examples and a Windows test.

## Contents

- [Install](#install)
- [Quick start](#quick-start)
- [API](#api)
- [How it works](#how-it-works)
- [What it does not do](#what-it-does-not-do)
- [Check that it is holding](#check-that-it-is-holding)
- [Files](#files)
- [Tests](#tests)

## Install

The package is not published; modules in this repo use it through a local
`replace`. In the caller's `go.mod`:

```
require github.com/wargasipil/san_awake v0.0.0-00010101000000-000000000000

replace github.com/wargasipil/san_awake => ../../packages/san_awake
```

Adjust the `replace` path to where the caller sits, then run `go mod tidy`
in the caller (it adds `github.com/godbus/dbus/v5`, which is compiled only
on Linux and the BSDs).

## Quick start

Keep the computer awake while a job runs:

```go
release, err := san_awake.Hold("Building the tower")
if err != nil {
	log.Printf("keep awake: %v; running anyway", err)
}
defer release() // never nil, so safe to defer even after an error

runTheLongJob()
```

Do something after the computer wakes up:

```go
stop := san_awake.OnWake(func() {
	reconnect() // connections, schedules, anything sleep may have broken
})
defer stop()
```

Both are in [`example_test.go`](example_test.go); `go doc` shows them as
the examples of `Hold` and `OnWake`.

## API

### `func Hold(reason string) (release func(), err error)`

Keeps the computer from idle sleep until `release()` is called.

- `reason` is shown where the system shows one (Linux: `systemd-inhibit
  --list`). Windows and macOS ignore it.
- `release` is never nil. After an error it does nothing, so
  `defer release()` is safe before checking `err`. Calling it more than once
  is fine; only the first call does anything.
- Holds are independent. Two `Hold` calls give two holds, and the computer
  stays awake while either is held.
- Every hold ends when the process ends, even on a crash or kill, so a
  stuck hold cannot outlive the program.
- Errors: `ErrUnsupported` where nothing can keep the computer awake (see
  below); on Windows, the system call's error; on macOS, the error starting
  `caffeinate`. A failed Hold changes nothing: the computer sleeps as it
  would have.

### `func OnWake(woke func()) (stop func())`

Calls `woke` each time the computer wakes from a sleep (or hibernation)
longer than 30 seconds, within about 10 seconds of waking.

- `woke` runs on a goroutine of OnWake's own, one call at a time. A slow
  `woke` delays the next check, but a sleep that happens while it runs is
  still caught afterwards.
- `stop()` ends the watching. It may be called more than once, and it does
  not wait for a `woke` that is already running.
- OnWake needs nothing from the system and never fails. It costs one
  goroutine and a 10-second ticker per call.

### `var ErrUnsupported`

`san_awake: this system cannot be kept awake`. Returned by `Hold` on systems
with no way to hold, and on Linux/BSD when logind is not reachable (no
systemd or elogind, no system D-Bus, or the inhibit call was refused).
Check it with `errors.Is(err, san_awake.ErrUnsupported)`.

## How it works

### Hold

| System | Mechanism | Release |
| --- | --- | --- |
| Windows | `SetThreadExecutionState(ES_CONTINUOUS \| ES_SYSTEM_REQUIRED)` on an OS thread locked for this hold | `SetThreadExecutionState(ES_CONTINUOUS)` on that thread, then the thread is freed |
| macOS | starts `/usr/bin/caffeinate -i -w <pid>` (an idle-sleep assertion that also ends when this process does) | kills that `caffeinate` |
| Linux, FreeBSD, OpenBSD, NetBSD | logind `org.freedesktop.login1.Manager.Inhibit("sleep", "san_awake", reason, "block")` over the system D-Bus; the hold lasts while the returned file is open | closes the file and the D-Bus connection |
| anything else (illumos, Plan 9, WASI, ...) | none: `ErrUnsupported` | nothing to release |

Windows keeps the execution state per thread, and Go moves goroutines
between threads, so each hold gets its own goroutine pinned with
`runtime.LockOSThread` and parked until release. That is one OS thread per
hold: hold a few, not thousands.

### OnWake

The wall clock keeps moving while the computer sleeps; a clock that counts
only time awake does not. Every 10 seconds OnWake compares how far each
moved since the last check. When the wall clock moved more than 30 seconds
further than the awake clock, the computer slept, and `woke` is called.

The awake clock is:

- Windows: `QueryUnbiasedInterruptTime`, which Windows documents as leaving
  out sleep and hibernation (Go's own monotonic clock there keeps counting
  through sleep). If that call fails, Go's monotonic clock is used.
- Everywhere else: Go's monotonic clock, which stops during sleep on macOS,
  Linux and the BSDs.

## What it does not do

- **The display can still turn off.** Hold asks for the system to stay up
  (`ES_SYSTEM_REQUIRED`, `caffeinate -i`), not the screen.
- **The user can still put the computer to sleep.** On Windows and macOS,
  Sleep from the menu, the power button and closing the lid all still work.
  On Linux, logind refuses other sleep requests while the hold lasts, but by
  default still sleeps on a lid close (`LidSwitchIgnoreInhibited=yes` in
  `logind.conf`).
- **No shutdown or restart blocking**, and no screen-saver control.
- **Clock changes look like sleep.** Setting the wall clock forward by more
  than 30 seconds (by hand, or a big NTP correction) makes OnWake call
  `woke` once though nothing slept. Setting it back does not.
- **Short sleeps are not reported.** A sleep of 30 seconds or less is
  ignored, and the call comes up to about 10 seconds after waking.

## Check that it is holding

- **Windows, no admin:** `CallNtPowerInformation(SystemExecutionState)` from
  `powrprof.dll` has bit `0x1` (`ES_SYSTEM_REQUIRED`) set while held;
  `TestHoldWindows` does exactly this. On San's PC it read `0x00000000`
  before Hold, `0x00000001` while held and `0x00000000` after release.
- **macOS:** `pmset -g assertions` lists `caffeinate` with
  `PreventUserIdleSystemSleep` while held.
- **Linux:** `systemd-inhibit --list` shows a `sleep` / `block` lock by
  `san_awake` with your reason as WHY.

## Files

| File | What |
| --- | --- |
| `awake.go` | package doc, `Hold`, `OnWake`, `ErrUnsupported`, the clock-gap watcher |
| `awake_windows.go` | Windows hold and the unbiased interrupt-time clock |
| `awake_darwin.go` | macOS hold through `caffeinate` |
| `awake_logind.go` | Linux/BSD hold through logind over D-Bus |
| `awake_none.go` | every other system: `ErrUnsupported` |
| `awake_clock.go` | the awake clock on every system but Windows |
| `awake_test.go` | `TestOnWake` (fake clocks), `TestHold` |
| `awake_windows_test.go` | `TestHoldWindows` (reads the system execution state) |
| `example_test.go` | `ExampleHold`, `ExampleOnWake` (compiled, not run) |
| `LICENSE` | the original MIT license |

Dependencies: `github.com/godbus/dbus/v5` (Linux and BSDs only) and,
through it, `golang.org/x/sys`. Nothing else outside the standard library.

## Tests

```
go test -race ./...
```

- `TestOnWake` drives the watcher with fake clocks: no call without a gap,
  none for a 30-second gap, exactly one for a two-hour gap.
- `TestHold` holds and releases; on macOS it also checks `caffeinate`
  runs while held and stops after release is called twice.
- `TestHoldWindows` checks Windows reports `ES_SYSTEM_REQUIRED` while held.

The other systems' code is checked with vet from Windows (cgo off, since
there is no cross C compiler here):

```
for os in linux darwin freebsd illumos; do CGO_ENABLED=0 GOOS=$os go vet ./...; done
```

No test puts the computer to sleep, so a real wake is not tested
automatically. To try one by hand, run a small program that calls `OnWake`
with a print, sleep the computer for over a minute, and wake it.
