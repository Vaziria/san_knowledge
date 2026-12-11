// End-to-end check of San Piano in headless Chromium: it starts
// `san_piano serve -test-input` on 127.0.0.1:7491 with a temporary songs
// folder, records a take by playing MIDI through the test input, checks the
// score, saves it, changes settings, plays it back, edits notes by hand (keys,
// letters, the piano, undo), shows not angka, prints both to PDF, renames,
// searches,
// records with Space, throws a take away and deletes the song. It also
// measures how close the metronome's first click comes out to the take's
// start as the server counts it, over a few cold starts.
//
//   bash ../build.sh          # builds bin/san_piano.exe with the page in it
//   npm run e2e               # from web/
//
// It needs a Chromium: CHROME=<path to chrome.exe>, or Playwright's own
// (npx playwright-core install chromium), or Chrome itself; each run uses a
// fresh temporary profile, never your own. Off Windows (`san test e2e` on the
// e2e PC) it runs bin/san_piano and Playwright's own Chromium. It is always
// headless: page.pdf() works in headless Chromium only.
import { chromium } from 'playwright-core';
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const exe = path.resolve(here, '../../bin/san_piano' + (process.platform === 'win32' ? '.exe' : ''));
const BASE = 'http://127.0.0.1:7491';
const DIR = fs.mkdtempSync(path.join(os.tmpdir(), 'san_piano_e2e-'));
const SHOT = path.join(DIR, 'shots');
fs.mkdirSync(path.join(DIR, 'songs'));
fs.mkdirSync(SHOT);
const SONGS = path.join(DIR, 'songs');

function findChrome() {
  if (process.env.CHROME) return process.env.CHROME;
  if (process.platform !== 'win32') return undefined; // Playwright's own
  const pw = path.join(process.env.LOCALAPPDATA ?? '', 'ms-playwright');
  if (fs.existsSync(pw)) {
    for (const d of fs.readdirSync(pw).filter((d) => /^chromium-\d+$/.test(d)).sort().reverse()) {
      for (const sub of ['chrome-win64', 'chrome-win']) {
        const p = path.join(pw, d, sub, 'chrome.exe');
        if (fs.existsSync(p)) return p;
      }
    }
  }
  return 'C:/Program Files/Google/Chrome/Application/chrome.exe';
}
const launch = () =>
  chromium.launch({ executablePath: findChrome(), headless: true, args: ['--autoplay-policy=no-user-gesture-required'] });

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const midi = (status, data1, data2) =>
  fetch(BASE + '/api/test/midi', { method: 'POST', body: JSON.stringify({ status, data1, data2 }) });
const results = [];
const check = (name, ok, detail = '') => {
  results.push(`${ok ? 'PASS' : 'FAIL'} ${name}${detail ? ': ' + detail : ''}`);
};

if (!fs.existsSync(exe)) {
  console.error(`no ${exe}: run build.sh first`);
  process.exit(2);
}
const server = spawn(exe, ['serve', '-listen', '127.0.0.1:7491', '-dir', SONGS, '-open=false', '-test-input'], {
  stdio: 'ignore',
});
let up = false;
for (let i = 0; i < 50 && !up; i++) {
  await sleep(100);
  up = await fetch(BASE + '/api/state').then((r) => r.ok, () => false);
}
if (!up) {
  server.kill();
  console.error('san_piano serve did not answer on 127.0.0.1:7491 (is something else on that port?)');
  process.exit(2);
}

try {
  const browser = await launch();
  const page = await browser.newPage({ viewport: { width: 1400, height: 900 } });
  const errors = [];
  page.on('console', (m) => m.type() === 'error' && errors.push(m.text()));
  page.on('pageerror', (e) => errors.push(String(e)));
  page.on('dialog', (d) => d.accept());
  // The print dialog can't be answered headless: count the calls instead,
  // and make the PDF with page.pdf().
  await page.addInitScript(() => {
    window.print = () => {
      window.__printed = (window.__printed ?? 0) + 1;
    };
  });

  await page.goto(BASE);
  await page.waitForSelector('.device');
  // Off Windows there is no MIDI backend (san_piano.ErrUnsupported), so the
  // page says so instead of looking for a piano.
  check(
    'device shows no piano',
    (process.platform === 'win32' ? /No piano found/ : /only supported on Windows/).test(await page.textContent('.device')),
  );
  check('test input pill', (await page.locator('.pill').count()) === 1);

  // Tempo 120, 4/4.
  await page.fill('input[aria-label="Tempo in BPM"]', '120');
  await page.press('input[aria-label="Tempo in BPM"]', 'Enter');
  await page.selectOption('select[aria-label="Time signature"]', '4');

  // Record. The take's start is the count-in's first click; at 120 BPM the
  // count-in bar lasts 2 s, so beat b of the song is at 2 + b/2 s.
  await page.click('button.record');
  const countText = await page.textContent('.docbar');
  check('count-in shown at once', /Count-in/.test(countText), countText);
  // The take's start as the server counts it: elapsed is negative until then.
  await page.waitForSelector('button.record.on');
  const before = Date.now();
  const st0 = await (await fetch(BASE + '/api/state')).json();
  const t0 = (before + Date.now()) / 2 - st0.take.elapsed * 1000;

  // Right hand: C4 D4 E4 F4 | G4 (half) E4 (half). Left hand: C3+G3 whole, C3+E3 whole.
  const notes = [
    [60, 0, 1], [62, 1, 1], [64, 2, 1], [65, 3, 1], [67, 4, 2], [64, 6, 2],
    [48, 0, 4], [55, 0, 4], [48, 4, 4], [52, 4, 4],
  ];
  const lead = 0; // t0 is the take's start already
  const events = [];
  for (const [n, beat, len] of notes) {
    events.push([lead + 2000 + beat * 500, 0x90, n, 90]);
    events.push([lead + 2000 + (beat + len) * 500 - 40, 0x80, n, 64]);
  }
  events.sort((a, b) => a[0] - b[0]);
  for (const [at, s, n, v] of events) {
    const wait = at - (Date.now() - t0);
    if (wait > 0) await sleep(wait);
    await midi(s, n, v);
    if (at === lead + 2000 + 4 * 500) {
      // halfway: the live score has bar 1 and keys light up
      const svgNotes = await page.locator('.score svg .vf-stavenote').count();
      check('live score while recording', svgNotes > 0, `${svgNotes} notes drawn`);
      check('recording status', /Recording/.test(await page.textContent('.docbar')));
    }
  }
  await midi(0x90, 72, 80); // a key held while stopping: lights up
  await sleep(150);
  check('key lights on the keyboard', (await page.locator('.keyboard .down').count()) === 1);
  await midi(0x80, 72, 0);
  await sleep(300);
  await page.click('button.record.on');
  await page.waitForSelector('text=New take');
  // The note count replaces the recording hint a moment after Stop: wait for
  // it (up to 5 s) rather than reading the line once.
  await page
    .waitForFunction(() => /notes/.test(document.querySelector('.docbar .meta')?.textContent ?? ''), null, {
      timeout: 5000,
    })
    .catch(() => {});
  const meta = await page.textContent('.docbar .meta');
  check('stopped take has 11 notes', /11 notes/.test(meta), meta);
  await page.screenshot({ path: path.join(SHOT, '1-take.png') });

  // Check the written score through the API.
  const st = await (await fetch(BASE + '/api/state')).json();
  const xml = st.take.view.musicxml;
  const steps = [...xml.matchAll(/<step>(\w)<\/step><octave>(\d)<\/octave><\/pitch><duration>(\d+)<\/duration>/g)].map(
    (m) => `${m[1]}${m[2]}:${m[3]}`,
  );
  const treble = steps.filter((x) => x[1] >= '4').slice(0, 6).join(' ');
  const bass = steps.filter((x) => x[1] < '4').join(' ');
  check('treble notes', treble === 'C4:4 D4:4 E4:4 F4:4 G4:8 E4:8', steps.join(' '));
  check('bass chords', bass === 'C3:16 G3:16 C3:16 E3:16', bass);
  check('key guessed C major', st.take.view.key === 'C major', st.take.view.key);
  check('measure 1 starts after the count-in', Math.abs(st.take.view.start - 2) < 0.01, String(st.take.view.start));

  // Save.
  await page.fill('.docbar input[aria-label="Song name"]', 'Tes Lagu');
  await page.click('button.primary');
  await page.waitForSelector('aside li.selected >> text=Tes Lagu');
  const files = fs.readdirSync(SONGS).sort();
  check('saved files', files.join(',') === 'Tes Lagu.json,Tes Lagu.mid,Tes Lagu.musicxml', files.join(','));
  check('MIDI file', fs.readFileSync(path.join(SONGS, 'Tes Lagu.mid')).subarray(0, 4).toString() === 'MThd');

  // Settings rewrite the saved song.
  await page.selectOption('select[aria-label="Key signature"]', '2');
  await sleep(500);
  const song = await (await fetch(BASE + '/api/songs/' + encodeURIComponent('Tes Lagu'))).json();
  check('key changed to D major on disk', /<fifths>2<\/fifths>/.test(fs.readFileSync(path.join(SONGS, 'Tes Lagu.musicxml'), 'utf8')), song.view.key);
  await page.selectOption('select[aria-label="Key signature"]', 'auto');
  await sleep(400);

  // Play it back: the cursor moves and keys light green.
  await page.click('text=▶ Play');
  await sleep(300);
  check('playing', (await page.locator('text=■ Stop playing').count()) === 1);
  let sawGreen = 0;
  const positions = new Set();
  for (let i = 0; i < 20; i++) {
    await sleep(150);
    sawGreen = Math.max(sawGreen, await page.locator('.keyboard .playing').count());
    const left = await page.evaluate(() => {
      const c = document.querySelector('img[id^="cursorImg"]');
      return c && c.style.display !== 'none' ? c.style.left : null;
    });
    if (left) positions.add(left);
  }
  check('keys light during playback', sawGreen > 0, `${sawGreen} at once`);
  check('cursor follows', positions.size >= 3, [...positions].join(' '));
  await page.screenshot({ path: path.join(SHOT, '2-playing.png') });
  await page.click('text=■ Stop playing');
  await sleep(200);
  check('playback stops', (await page.locator('text=▶ Play').count()) === 1);

  // --- Hand editing (on the saved song "Tes Lagu", key back on Auto).
  const songNow = async () => (await fetch(BASE + '/api/songs/' + encodeURIComponent('Tes Lagu'))).json();
  const notesOf = (sg) => sg.view.written.map((w) => `${w.pitch}@${w.start}+${w.dur}`).join(' ');
  const drawings = async () => Number(await page.getAttribute('.score', 'data-drawings'));
  const redrawn = (before) =>
    page.waitForFunction((b) => Number(document.querySelector('.score')?.dataset.drawings) > b, before, { timeout: 5000 });
  const press = async (key) => {
    const d = await drawings();
    await page.keyboard.press(key);
    await redrawn(d);
    await sleep(150); // the server's answer to the newest edit
  };
  const hint = () => page.textContent('.editbar .hint');
  const has = (sg, pitch, start, dur) => sg.view.written.some((w) => w.pitch === pitch && w.start === start && (dur === undefined || w.dur === dur));

  const orig = await songNow();
  check('song starts without edits', orig.view.edited === false && orig.view.written.length === 11, notesOf(orig));
  await page.locator('.score svg .vf-notehead').first().click();
  await sleep(100);
  let h = await hint();
  check('a click selects the first note, C4', /^C4 selected/.test(h), h);
  check('the selection is shown in blue', (await page.locator('.score .sel').count()) === 1);
  await press('ArrowUp');
  let sg = await songNow();
  check('↑ makes it C#4, saved as an edit', sg.view.edited && has(sg, 61, 0, 4) && !has(sg, 60, 0), notesOf(sg));
  check('tempo and shortest note are locked', (await page.locator('input[aria-label="Tempo in BPM"]').isDisabled()) &&
    (await page.locator('select[aria-label="Shortest note"]').isDisabled()));
  check('"edited by hand" shows', (await page.locator('.docbar .badge').count()) === 1);
  await press('6');
  sg = await songNow();
  check('6 makes it a half note, written over D4', has(sg, 61, 0, 8) && !has(sg, 62, 4), notesOf(sg));
  await press('Control+z');
  await press('Control+z');
  sg = await songNow();
  check('undo twice: as played again, no edits', !sg.view.edited && notesOf(sg) === notesOf(orig), notesOf(sg));
  await press('Control+y');
  sg = await songNow();
  check('redo', sg.view.edited && has(sg, 61, 0, 4), notesOf(sg));

  // Move to E4, delete it, write an A on the rest.
  await page.locator('.score svg .vf-notehead').first().click();
  await sleep(100);
  await page.keyboard.press('ArrowRight');
  await page.keyboard.press('ArrowRight');
  await sleep(100);
  h = await hint();
  check('→→ moves to E4', /^E4 selected/.test(h), h);
  await press('Delete');
  sg = await songNow();
  h = await hint();
  check('Delete leaves a rest, selected', !has(sg, 64, 8) && /^Rest selected/.test(h), h);
  await page.keyboard.press('5'); // new notes are quarters
  await press('a');
  sg = await songNow();
  h = await hint();
  check('"a" writes A4 on the rest, then moves on to F4', has(sg, 69, 8, 4) && /^F4 selected/.test(h), `${notesOf(sg)} | ${h}`);

  // Enter from the piano: C5 replaces F4.
  await page.check('text=Enter from piano');
  const d0 = await drawings();
  await midi(0x90, 72, 90);
  await midi(0x80, 72, 0);
  await redrawn(d0);
  await sleep(150);
  sg = await songNow();
  h = await hint();
  check('a key on the piano replaces the selected note', has(sg, 72, 12, 4) && !has(sg, 65, 12) && /^G4 selected/.test(h), `${notesOf(sg)} | ${h}`);
  await page.uncheck('text=Enter from piano');

  // Shift+letter adds to the chord: G4 gets a B4 above it.
  await press('Shift+B');
  sg = await songNow();
  check('Shift+B adds B4 to the G4', has(sg, 71, 16, 8) && has(sg, 67, 16, 8), notesOf(sg));

  // The edited notes play back.
  await page.click('text=▶ Play');
  let lit = 0;
  for (let i = 0; i < 8; i++) {
    await sleep(150);
    lit = Math.max(lit, await page.locator('.keyboard .playing').count());
  }
  check('edited notes play back', lit > 0, `${lit} keys lit`);
  await page.click('text=■ Stop playing');
  await page.screenshot({ path: path.join(SHOT, '3-edited.png') });

  // The .mxl of the edited song.
  const mxl = Buffer.from(await (await fetch(BASE + '/api/songs/Tes%20Lagu/file/mxl')).arrayBuffer());
  check('.mxl download', mxl.subarray(0, 2).toString() === 'PK' && mxl.includes('mimetype') && mxl.includes('score.musicxml'), `${mxl.length} bytes`);

  // Undo all edits.
  await page.click('text=Undo all edits');
  await sleep(500);
  sg = await songNow();
  check('Undo all edits: as played', !sg.view.edited && notesOf(sg) === notesOf(orig), notesOf(sg));
  check('tempo unlocked again', !(await page.locator('input[aria-label="Tempo in BPM"]').isDisabled()));

  // --- Not angka.
  await page.click('.views >> text=Not angka');
  await page.waitForSelector('.paper .angka');
  const head = await page.textContent('.paper .angka-head');
  const rows = await page.$$eval('.paper .angka-bar', (bars) =>
    bars.map((b) => [...b.querySelectorAll('.angka-row')].map((r) => r.textContent.replace(/\s/g, ''))),
  );
  check('not angka: Do = C, 4/4', /Do = C/.test(head) && /4\/4/.test(head), head);
  // The left hand's C3+G3 is a chord: 5 stacked over 1, held for the bar.
  check('not angka bars: 1 2 3 4 over (1 5) . . .', JSON.stringify(rows.slice(0, 2)) === JSON.stringify([['1234', '51...'], ['5.3.', '31...']]), JSON.stringify(rows.slice(0, 3)));
  check('no edit bar on not angka', (await page.locator('.editbar').count()) === 0);
  await page.screenshot({ path: path.join(SHOT, '4-notangka.png') });

  // --- Print / PDF, not angka then the staff.
  const pdfPages = (buf) => (buf.toString('latin1').match(/\/Type\s*\/Page[^s]/g) ?? []).length;
  const printed = () => page.evaluate(() => window.__printed ?? 0);
  await page.click('text=Print / PDF');
  await page.waitForSelector('.print-area .angka');
  await sleep(200);
  check('print opens for not angka', (await printed()) === 1);
  await page.emulateMedia({ media: 'print' });
  let pdf = await page.pdf({ preferCSSPageSize: true, printBackground: true });
  await page.emulateMedia({ media: 'screen' });
  fs.writeFileSync(path.join(DIR, 'notangka.pdf'), pdf);
  check('not angka PDF', pdfPages(pdf) === 1, `${pdfPages(pdf)} pages, ${pdf.length} bytes`);
  await page.evaluate(() => window.dispatchEvent(new Event('afterprint')));
  await sleep(100);
  check('print area gone after printing', (await page.locator('.print-area').count()) === 0);

  await page.click('.views >> text=Not balok');
  await page.waitForSelector('.paper .score svg');
  await page.click('text=Print / PDF');
  await page.waitForSelector('.print-area .print-score svg');
  await page.waitForFunction(() => (window.__printed ?? 0) >= 2, null, { timeout: 5000 });
  await page.emulateMedia({ media: 'print' });
  pdf = await page.pdf({ preferCSSPageSize: true, printBackground: true });
  await page.emulateMedia({ media: 'screen' });
  fs.writeFileSync(path.join(DIR, 'staff.pdf'), pdf);
  check('staff PDF: one A4 page', pdfPages(pdf) === 1 && pdf.length > 5000, `${pdfPages(pdf)} pages, ${pdf.length} bytes`);
  await page.evaluate(() => window.dispatchEvent(new Event('afterprint')));

  // Rename.
  await page.fill('.docbar input[aria-label="Song name"]', 'Tes Lagu 2');
  await page.press('.docbar input[aria-label="Song name"]', 'Enter');
  await page.waitForSelector('aside li >> text=Tes Lagu 2');
  check('renamed on disk', fs.existsSync(path.join(SONGS, 'Tes Lagu 2.mid')) && !fs.existsSync(path.join(SONGS, 'Tes Lagu.mid')));

  // Search.
  await page.fill('input[aria-label="Search songs"]', 'zzz');
  check('search filters', (await page.locator('aside li.none').count()) === 1);
  await page.fill('input[aria-label="Search songs"]', '');

  // Space records, Space stops, then throw the take away.
  await page.click('header');
  await page.keyboard.press('Space');
  await sleep(400);
  check('space records', (await page.locator('button.record.on').count()) === 1);
  await page.keyboard.press('Space');
  await page.waitForSelector('text=Throw away');
  await page.click('text=Throw away');
  await sleep(300);
  check('take thrown away', (await page.locator('aside li.take').count()) === 0);

  // Delete.
  await page.click('aside li >> text=Tes Lagu 2');
  await page.waitForSelector('button.danger >> text=Delete');
  await page.click('button.danger >> text=Delete');
  await sleep(400);
  check('deleted', fs.readdirSync(SONGS).filter((f) => !f.startsWith('.')).length === 0, fs.readdirSync(SONGS).join(','));

  check('no console errors', errors.length === 0, errors.join(' | '));
  await browser.close();

  // The metronome against the server's clock, over cold starts: when the
  // first clicks come out of the speakers (per the audio clock) compared with
  // the take's start as the server counts it.
  for (let run = 0; run < 5; run++) {
    const b = await launch();
    const p = await b.newPage();
    p.on('dialog', (d) => d.accept());
    await p.addInitScript(() => {
      window.__clicks = [];
      const start = OscillatorNode.prototype.start;
      OscillatorNode.prototype.start = function (when) {
        const ts = this.context.getOutputTimestamp();
        window.__clicks.push(ts.performanceTime + (when - ts.contextTime) * 1000);
        return start.call(this, when);
      };
    });
    await p.goto(BASE);
    await p.waitForSelector('.device');
    await p.fill('input[aria-label="Tempo in BPM"]', '120');
    await p.press('input[aria-label="Tempo in BPM"]', 'Enter');
    await p.click('button.record');
    await p.waitForSelector('button.record.on');
    // The take's start in the page's clock, from the quickest of a few asks
    // (a slow answer would put the midpoint off).
    const serverStart = await p.evaluate(async () => {
      let best = { rtt: Infinity, start: 0 };
      for (let i = 0; i < 6; i++) {
        const a = performance.now();
        const st = await (await fetch('/api/state')).json();
        const b = performance.now();
        if (b - a < best.rtt) best = { rtt: b - a, start: (a + b) / 2 - st.take.elapsed * 1000 };
      }
      return best.start;
    });
    await p.waitForTimeout(1800);
    const clicks = (await p.evaluate(() => window.__clicks.slice(0, 4))).map((c) => c - serverStart);
    const gaps = clicks.slice(1).map((c, i) => c - clicks[i]);
    check(
      `metronome in time with the take (cold start ${run + 1})`,
      Math.abs(clicks[0]) < 30 && gaps.every((g) => Math.abs(g - 500) < 5),
      `clicks at ${clicks.map((c) => c.toFixed(0)).join(', ')} ms`,
    );
    await p.click('button.record.on');
    await p.waitForSelector('text=Throw away');
    await p.click('text=Throw away');
    await b.close();
  }
} catch (e) {
  check('the run went through', false, String(e).split('\n')[0]);
} finally {
  server.kill();
}
console.log(results.join('\n'));
const failed = results.filter((r) => r.startsWith('FAIL')).length;
// Kept when something failed, to look at; KEEP=1 keeps it anyway.
if (failed || process.env.KEEP) console.log(`songs and screenshots in ${DIR}`);
else fs.rmSync(DIR, { recursive: true, force: true });
process.exit(failed ? 1 : 0);
