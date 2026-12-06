# San Piano: the score page

San Piano writes what you play on the piano as a score while you play. You
save it and play it back, fix notes by hand, read it as staff notation (not
balok) or Indonesian number notation (not angka), print it or save it as a
PDF, and export it as MusicXML for other programs. It is for writing songs:
catch a melody or a chord progression, see it as notation, keep it, and work
on it further (the user, 2026-12-06: "the main is when i play, is write
partiture on web that can i save and play again"; "its for help me to write a
song").

## Start it

```powershell
bash build.sh                 # or pwsh build.ps1: builds the page, vets, tests, builds bin/san_piano.exe
bin\san_piano.exe serve       # then open http://127.0.0.1:7490 (it opens by itself)
```

Plug the piano in by USB. The header shows its name with a green dot, or "No
piano found" with a red one. San Piano looks for it every two seconds, so it
can be plugged in or switched on after the page is open, and it finds the
piano again after a replug.

| Flag | Default | What it does |
| --- | --- | --- |
| `-listen` | `127.0.0.1:7490` | where the page is served. 127.0.0.1 keeps it on this PC, with no firewall prompt |
| `-dir` | `D:/music/san_piano` | the songs folder, created when missing (the user, 2026-12-06: "2a") |
| `-device` | the first MIDI input | which input: its number from `san_piano device list`, or part of its name |
| `-open` | `true` | open the page in the default browser |
| `-test-input` | `false` | adds `POST /api/test/midi`, which plays a MIDI message as if the piano had sent it (for tests) |

## Use it

1. **Set the tempo and time** (BPM, 2/4 to 6/4) first. Notes are placed on
   the metronome's beats, so play along with it.
2. **● Record** (or Space). The metronome counts in one bar (always audible),
   then keeps clicking if **Metronome** is ticked. Play.
3. The score is written as you play, about every 150 ms. Keys you press light
   up blue on the keyboard at the bottom.
4. **■ Stop** (or Space). The take shows as **New take**, not saved. Give it a
   name and **Save**, or **Throw away**. Until then it is kept in the folder as
   `.unsaved.json`, so a restart doesn't lose it. Recording again asks before
   it replaces an unsaved take.
5. **▶ Play** plays it back as you played it (your timing and touch, with the
   sustain pedal), on a sampled grand piano. A green cursor follows the score
   and the keys light green. Esc or **■ Stop playing** stops it.

These settings can be changed after recording. The song is then written again
and its files are rewritten:

- **Shortest note:** 1/16 or 1/8. Every start and end snaps to it; 1/8 gives a
  simpler score when 1/16 shows too many small values.
- **Key:** Auto guesses it from the notes (and shows the guess), or pick the
  key signature yourself. Black keys are spelled from the key: sharps in sharp
  keys, flats in flat keys.
- **Hands split at:** notes from this key up go on the treble staff. Middle C
  (C4) by default.
- **Tempo and time** can be changed too. That moves every note to new beats,
  so it is only useful if the take was played at a tempo other than the
  metronome's.

**Sound from PC** plays the keys through the PC as you press them, for a
keyboard without its own speakers. Your piano's own sound is not affected.

A saved song has **MIDI**, **MusicXML** and **.mxl** downloads, **Print /
PDF**, **Show in folder** (opens Explorer on it), **Delete** (asks first;
removes its three files) and a name field that renames it. The list on the
left has a search box and pages of 40.

## Edit by hand

Fix wrong notes, or write new ones, on the score itself, MuseScore-style (the
user, 2026-12-06: "and can we edit manually by hand ?", then "a": edit on the
score). It works on a saved song and on the unsaved take, in the **Not balok**
view.

Click a note (or a rest) to select it; it turns blue. Then:

| Key | Does |
| --- | --- |
| ↑ / ↓ | the note a semitone up or down. Past the hand split it moves to the other staff |
| Ctrl+↑ / Ctrl+↓ | an octave up or down |
| Alt+↑ / Alt+↓ | select the next note up or down in a chord |
| ← / → | select the previous or next note or rest on the staff |
| 3 4 5 6 7 | length: 1/16, 1/8, 1/4, 1/2, whole (the edit bar's buttons too). Longer writes over the notes that follow, shorter leaves a rest. On a rest, it sets the length of the notes you write next |
| . | dotted, or not |
| Delete / Backspace | delete the note; the chord's last note leaves a rest |
| C D E F G A B | write that note (sharp or flat as the key signature has it), in the octave nearest the note before, on the selected staff. On a rest it writes there; on a note it replaces the chord, keeping its length. Then the selection moves on, so you can type a melody |
| Shift + C to B | add that note to the selected chord, above |
| N | **Enter from piano** on or off: keys you press on the piano write at the selection, like letters; keys struck together (within 70 ms) make a chord |
| Ctrl+Z / Ctrl+Y | undo / redo (200 steps) |
| Esc | drop the selection (and stop playback) |

The edit bar also has **+ Bar** (an empty bar at the end; writing past the end
adds one by itself), **− Bar** (the last bar, when it is empty), **Undo** and
**Redo**.

What changes once a song is edited:

- The edits are saved at once into the song's `.json`, next to what you
  played, and the `.mid` and `.musicxml` are written from them. "edited by
  hand" shows next to the song's name.
- **Playback** plays the edited notes as written, on the beat, so it sounds
  stiffer than your own playing. Notes you didn't touch keep how hard you
  struck them.
- **Tempo** and **Shortest note** are locked: they say where the played notes
  fall on the beats, so changing them and then throwing the edits away would
  put what you played on the wrong beats. Key, time and hand split still
  change.
- **Undo all edits** (asks first) goes back to what you played, snapped as
  before. Undoing every step of a song that had no edits does the same.

## Not angka

**Not angka** next to **Not balok** shows the song in Indonesian number
notation, which many Indonesian musicians and choirs read more easily (the
user, 2026-12-06: "all", with not angka among the four exports). It is the
same notes, edits included, read-only (edit in the Not balok view):

- **Do = <key>**: the numbers count from the major key of the key signature,
  1 do, 2 re, 3 mi, 4 fa, 5 sol, 6 la, 7 si. A minor song counts from its
  relative major (A minor: Do = C, with la, 6, as its home), as Indonesian
  song books do.
- A number lasts one beat; each **.** after it holds it one beat more. **0**
  is a rest, one per beat.
- Shorter notes are grouped in their beat with **one underline** (eighths)
  or **two** (sixteenths); a **.** inside the group holds the note before.
- A **dot above** is an octave up, **below** an octave down. The plain octave
  is chosen for each hand so it needs the fewest dots.
- A **slash** through a number raises it a semitone (/), a **backslash**
  lowers it (\).
- A chord's numbers are stacked, the highest on top. The right hand's row is
  above the left's; a hand with no notes is left out.

## Print and PDF

**Print / PDF** prints the view you are on: the staff on A4 pages, drawn for
paper, or the not angka. In the print dialog choose **Save as PDF** as the
printer to get a PDF file; that is how a browser page makes a PDF, and it
keeps the notes sharp (vector), at any zoom.

## Where songs are saved

Each song is three files in `D:/music/san_piano`, named after the song
(characters Windows forbids are left out; a second song with the same name
gets " (2)"):

| File | What it holds |
| --- | --- |
| `<name>.json` | the take as played: every key and pedal with its time and velocity, plus the settings. The source for the other two |
| `<name>.mid` | the take as played (not snapped), with tempo, time and key, starting at bar 1 |
| `<name>.musicxml` | the score as the page shows it, MusicXML 4.0. Open it in MuseScore, Sibelius, Finale or Dorico to add lyrics, dynamics and more |

**.mxl** (compressed MusicXML: the same score zipped, for programs and sites
that ask for it) is made when you click it, not kept.

MusicXML is the standard exchange format for notation (W3C Music Notation
Community Group). The tests check every kind of score San Piano writes against
the official MusicXML 4.0 schema (see Testing).

## How it works

```
piano --USB MIDI--> WinMM --> san_piano serve (127.0.0.1:7490)
                               | keys and the sustain pedal (Feed)
                               | recording: add to the take, t = seconds from the count-in's first click
                               | every ~150 ms: score.Build -> MusicXML -> event "score"
                               v
              page (your browser), GET /api/events (server-sent events)
                - draws MusicXML with OpenSheetMusicDisplay
                - metronome and piano samples with Web Audio
                - Record / Stop / Save / Play over the JSON API
```

**Timing.** The page and the server have to agree on where beat 1 is. When
you press Record, the page waits until its audio clock runs (a new audio
context takes up to half a second to start), schedules the first click
250 ms ahead, and works out from the audio output timestamp when that click
will come out of the speakers. It sends that delay with the Record request,
and the server starts the take at that moment. Key times come from the MIDI
driver (milliseconds since the input was opened), so the browser's own delays
don't affect them. Checked in headless Chromium over 6 cold starts: the
first click came within 21 to 24 ms of the take's start, with beats exactly
500 ms apart at 120 BPM.

**Writing the score** (`score.Build`):

1. Pair presses and releases into notes. A key pressed again before release
   ends the first note there; a key still held at Stop ends at Stop.
2. Snap starts and ends to the grid (sixteenths or eighths at the tempo). A
   note is at least one step long. The same key struck twice within one step
   counts once.
3. Split the hands at the split key.
4. **Legato:** a note let go a little before the next note on its staff
   (a gap no longer than the note and at most a beat) is written as lasting
   until that note. Hands release early; that is not a rest.
5. Notes that start together on a staff form a chord. A chord ends where the
   next one on its staff begins: each staff is written as one line of chords
   and rests.
6. Leave out whole empty bars before the first note (the count-in). A note
   played during the count-in keeps that bar, as a pickup.
7. Fill gaps with rests, split everything at barlines (tied over), and write
   each piece as whole, half, quarter, eighth or sixteenth values, dotted where
   they fit. Notes may start off the beat (a quarter on the "and", as pop
   songs have it). Rests follow the beats and have no dots.
8. Guess the key (Krumhansl-Schmuckler, weighing notes by length) unless one
   is set, and write accidentals the way engravers do: once per bar and line,
   not repeated on a tied note.

A hand-edited take skips steps 1, 2, 4 and 6: its notes (`edited.notes` in the
`.json`, each `{pitch, start, dur, vel}` in sixteenths from bar 1) are already
on the grid and stay where they were put. The score also hands the page every
note as written (`written`), which is what editing starts from and what not
angka is drawn from; written back unchanged as edits, they give the same
score (tested).

## API

All JSON, under `/api`, on the `-listen` address.

| Call | What it does |
| --- | --- |
| `GET /api/state` | the piano, whether it is recording, the take (being recorded or unsaved) with its score |
| `GET /api/events` | server-sent events: `state` (on connect and on changes), `device`, `midi` (each key and pedal), `score` (while recording), `songs` (the list changed) |
| `POST /api/record` `{settings, lead, replace}` | start a take; `lead` is ms until the first click is heard; 409 if an unsaved take exists and `replace` is false |
| `POST /api/stop` | stop; returns the take and its score |
| `PUT /api/take` `{settings?, edited?}` / `DELETE /api/take` | write the unsaved take again / throw it away |
| `POST /api/songs` `{name}` | save the unsaved take as a song |
| `GET /api/songs` | the songs, newest first |
| `GET /api/songs/{id}` | one song with its take, score and file paths |
| `PUT /api/songs/{id}` `{name?, settings?, edited?}` | rename, new settings, hand edits (the id follows the name) |
| `DELETE /api/songs/{id}` | delete its three files |
| `GET /api/songs/{id}/file/{mid,musicxml,mxl,json}` | download a file (`mxl` is made on request) |
| `POST /api/songs/{id}/reveal` | show it in Explorer |
| `POST /api/test/midi` `{status, data1, data2}` | only with `-test-input`: play a MIDI message |

Settings: `{"bpm": 90, "beats": 4, "beat_type": 4, "grid": 16, "key": null, "split": 60}`
(`key` is the number of sharps, negative for flats, or null to guess).

Edits: `"edited": {"notes": [{"pitch": 60, "start": 0, "dur": 4, "vel": 80}], "bars": 2}`
replaces the notes; `"edited": null` throws the edits away; leaving it out
keeps them. Keys must be on the piano (21 to 108), at most 20000 notes and
1000 bars. While a take has edits, a request that changes `bpm` or `grid`
without `"edited": null` is refused (400).

## Limits

- **Only x/4 time** (2/4 to 6/4). No 6/8 or 12/8, and no triplets or swing:
  they snap to the nearest sixteenth or eighth.
- **One line per staff.** A note held under moving notes in the same hand (a
  thumb holding while fingers move) is cut where the next note starts; it
  sounds right in the MIDI file and in playback, but the score shows it
  shorter. Hand edits work in the same single line: a chord ends where the
  next one on its staff begins.
- **Play with the metronome.** Without it the notes still snap to its beats,
  so free tempo comes out as odd rhythms.
- The score has no dynamics, pedal marks, lyrics or chord names. Add those in
  MuseScore from the MusicXML file.
- Editing has no copy and paste, triplets or ties you place yourself (ties
  come from lengths over barlines). Not angka can't be edited directly.
- Windows only (WinMM), one MIDI input at a time.
- Playback needs the 2 MB of piano samples, loaded on the first Play or on
  Record. They are embedded in the binary, so it works offline.

## Troubleshooting

| You see | What to do |
| --- | --- |
| "No piano found: plug it in and switch it on." | Plug in the USB cable and switch the piano on; the page finds it within two seconds. Check with `san_piano device list`. |
| An error naming the piano, such as "already in use" | Another program has the piano open (a DAW, `san_piano debug`, a browser page using Web MIDI). Close it; San Piano retries every two seconds. |
| `serve: listen tcp 127.0.0.1:7490: bind: ...` | San Piano is already running: open http://127.0.0.1:7490, or use `-listen 127.0.0.1:7492`. |
| "the page is not built" | Build with `build.sh` (or `npm run build` in `web/`), then rebuild the binary. |
| Every note is a beat or an eighth late or early | The tempo in the page is not the one you played at, or the take was played without listening to the metronome. Set the tempo (the notes move), or record again. |
| Too many sixteenths, ties and rests | Choose Shortest note 1/8. |
| Wrong key signature | Pick the key; Auto needs a few bars of notes to guess well. |
| "Lost the connection to San Piano" | The `serve` window was closed or stopped. Start it again; the page reconnects by itself. |
| No sound on Play | Click the page once (browsers start audio only after a click) and check the PC's volume. |
| Editing keys do nothing | Click a note first (it turns blue). A text field or menu with the cursor in it (the name, the tempo) takes the keys: click the score. Editing is off in the Not angka view and while recording. |
| Tempo or Shortest note can't be changed | The notes were edited by hand: **Undo all edits** first (see Edit by hand). |
| Print / PDF gives no file | Choose **Save as PDF** as the printer in the print dialog. |
| A blank page in the PDF | Set the print dialog's margins to Default and scale to 100%: the pages are laid out for A4. |

## Testing

```bash
go test ./...          # the score (quantizing, ties, chords, keys, spelling, MusicXML, .mxl, MIDI, edits),
                       # the MusicXML 4.0 schema check, and the server API
cd web && npm test     # editing and not angka (node --test)
cd web && npm run e2e  # the page in headless Chromium against bin/san_piano.exe serve -test-input
```

**Schema check** (`score/edit_test.go`, TestSchema): every kind of score the
package writes (the quantizing cases, a chromatic run in all 15 keys, 2/4 to
6/4 with ties and rests, an eighth grid, a hand-edited take) is validated
against the official MusicXML 4.0 schema, and the `.mxl` container against
its schema, with xmllint compiled to WebAssembly (`web/scripts/validate-xml.mjs`,
npm `xmllint-wasm`), offline. The schemas are in `score/testdata/schema` (W3C
Community Final Specification Agreement; the only change is that their
imports point at the local copies). The test also checks that a deliberately
broken file is refused. It needs node and `web/node_modules`; without them it
is skipped, except under `build.sh`, which sets `SAN_PIANO_SCHEMA=1` so it
must run.

`npm run e2e` starts its own server on 127.0.0.1:7491 with a temporary songs
folder. It records a take by playing MIDI through the test input and checks
the live score, the written notes and key, saving (three files on disk),
changing the key (the file is rewritten), playback (keys light, the cursor
moves), hand editing (click to select, ↑, a length key writing over the next
note, undo, redo, ← →, Delete, a letter on a rest, a key from the piano,
Shift+letter into a chord, the locks, playback of the edits, Undo all edits),
the `.mxl` download, not angka (Do = C, the numbers of the first bars, the
stacked chord), Print / PDF of both views (one A4 page each, made with
headless Chromium's PDF printer), renaming, search, Space to record and stop,
throwing a take away, deleting, and that the console stays free of errors. It
ends by measuring the metronome against the server's take start over five
cold starts (within 21 to 30 ms in every run so far). `KEEP=1` keeps its
folder with the songs, screenshots and the two PDFs. It needs a
Chromium: `CHROME=<path>`, Playwright's (`npx playwright-core install
chromium`), or Chrome; each run uses a fresh temporary profile.

## Credits

Piano samples: Salamander Grand Piano V3 by Alexander Holm, CC BY 3.0
(`web/public/samples/README.txt`). Score drawing: OpenSheetMusicDisplay
(BSD-3-Clause). MusicXML schemas: W3C Music Notation Community Group
(`score/testdata/schema/README.txt`). Schema validation: xmllint-wasm (MIT,
libxml2).
