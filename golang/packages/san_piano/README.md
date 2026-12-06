# san_piano

Read what is played on a MIDI piano or keyboard from Go: every key pressed
and released, with its note name and velocity, and the pedals. On top of it,
**San Piano**, a web page that writes what you play as a score (partitur)
while you play, saves it, and plays it back.

Module `github.com/wargasipil/san_piano`, Go 1.26, standard library only, no
cgo. Windows only for now: it uses WinMM (`winmm.dll`), which the Windows MIDI
Services of Windows 11 still serve, so USB instruments work as plugged in. On
other systems `Devices` and `Open` return `ErrUnsupported`.

## San Piano: play, see the score, save, play it again

```powershell
bash build.sh                       # or pwsh build.ps1: the page, vet, test, bin/san_piano.exe
bin\san_piano.exe serve             # opens http://127.0.0.1:7490
```

Set the tempo, press **● Record** (or Space), wait for the one-bar count-in
and play. The score appears as you play: right hand on the treble staff, left
hand on the bass staff, snapped to the metronome's beats. Stop, name it, save.
Songs are kept in `D:/music/san_piano` as the take (`.json`), a MIDI file
(`.mid`) and a MusicXML score (`.musicxml`, which MuseScore opens). **▶ Play**
plays a song back with a grand piano sound while a cursor follows the score.
Click a note to fix it by hand (MuseScore-style keys, or from the piano), read
the song as **not angka**, **Print / PDF** either view, and download `.mid`,
`.musicxml` or `.mxl`.

The guide, with how it works, its limits and troubleshooting:
[docs/serve.md](docs/serve.md).

| Path | What it is |
| --- | --- |
| `score/` | the take, snapped to a grid (or as edited by hand) and written on a grand staff; MusicXML, `.mxl` and MIDI writers; the MusicXML 4.0 schemas in `testdata/schema` |
| `server/` | the page's server: the piano, recording, the songs folder, the API, the embedded page |
| `web/` | the page (React, Vite, OpenSheetMusicDisplay): editing (`src/edit.ts`), not angka (`src/angka.ts`), printing; built into `server/dist` |
| `cmd/san_piano/` | the `serve`, `debug` and `device list` commands |

## The other commands

```powershell
bin\san_piano.exe device list       # 0  General MIDI
bin\san_piano.exe debug             # show what is pressed on the first input
bin\san_piano.exe debug -device 1   # or pick it by number, or part of the name
bin\san_piano.exe debug -f debug.txt   # and save the lines to debug.txt too
```

```
== listening to General MIDI (input 0); press something, Ctrl+C to stop
    2.155s  90 4D 63  F5    77  on   velocity  99
    2.267s  80 4D 40  F5    77  off
    3.020s  B0 40 7F  sustain pedal down (127)
```

Each line is the time since the input was opened, the raw MIDI bytes, and
what they mean. Clock and active-sensing messages, which some instruments send
several times a second, are not shown.

With `-f`, the same lines are written to the file as they appear, so it is
complete even if the window is closed instead of stopped with Ctrl+C. An
existing file is replaced. The `==` status lines are not saved.

## The package

```go
package main

import (
	"fmt"
	"log"

	san_piano "github.com/wargasipil/san_piano"
)

func main() {
	d, err := san_piano.Find("") // the first input; or "1", or part of a name
	if err != nil {
		log.Fatal(err) // san_piano.ErrNoDevice: not plugged in or switched off
	}
	in, err := san_piano.Open(d.ID)
	if err != nil {
		log.Fatal(err) // e.g. another program holds the input
	}
	defer in.Close()

	for ev := range in.Events() { // closed by Close
		switch ev.Kind {
		case san_piano.NoteOn:
			fmt.Println("press", ev.Note, ev.Velocity) // press C4 87
		case san_piano.NoteOff:
			fmt.Println("release", ev.Note)
		case san_piano.ControlChange:
			if ev.Controller == san_piano.SustainPedal {
				fmt.Println("sustain", ev.Value >= 64)
			}
		}
	}
}
```

- `Note` 60 is middle C, which `String` calls `C4` (scientific pitch; Yamaha
  calls it C3). An 88-key piano runs from `A0` (21) to `C8` (108).
- A note-on with velocity 0, which many keyboards send to release a key,
  arrives as `NoteOff`.
- `Events` buffers 1024 events; a reader that stops reading loses the rest.
- `Parse` decodes a raw three-byte message, for use without a device.
