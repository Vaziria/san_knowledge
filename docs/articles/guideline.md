# Article guideline

How articles for Medium are written and stored in this repo. Articles are drafts; they reach Medium as a Medium draft that `san_remote_apps medium` makes (see "Publishing to Medium").

## Layout

```
docs/articles/
  guideline.md                       this file
  foreign_terms_wordlist.md          which terms stay English, which stay Indonesian
  dialectical_writing.md             how an article argues: claim, objection, resolution
  <topic>/
    <title-slug>.md                  one file per article
    assets/
      <name>.svg                     diagram source
      <name>.png                     the render uploaded to Medium
```

- **Topic folder:** kebab-case, named by the topic, not by an article (`create-own-vpn`).
- **Article file:** the slug of its title. Lowercase, words joined by `-`, brackets and punctuation dropped: "[Seri Membuat VPN Sendiri Bagian 1] Apa itu VPN?" becomes `seri-membuat-vpn-sendiri-bagian-1-apa-itu-vpn.md`. Renaming the title renames the file.
- **Assets:** everything an article shows lives in its topic's `assets/`, linked relatively (`assets/<name>.png`).
- **Online drafts:** none. Articles live only as files here, never as claude.ai Artifacts or Claude Docs, unless the user asks (CLAUDE.md, "Online artifacts").

## Educational only

Articles teach concepts. They may explain an architecture we built, but they never point back to it.

- **No references to our work:**
  - no names of our packages, products or repos
  - no links to our GitHub organisations or releases
  - no file names, function names or types from our code
  - no commands or flags of our tools
- **No internals.** No hostnames, tunnel ids, URLs, keys, paths, account names, or defaults that identify our setup, such as our overlay range.
- **Code:** examples are written fresh for the article, as small as the point needs. Never paste or adapt code from our repos.
  - Build the code in a scratch module first, and run it, including its tests and `-race`, before it goes into the article.
  - After writing, extract the article's code blocks and check them against the tested files, so what readers copy is what ran. A block that shows a whole file must equal it. An excerpt must appear in the file exactly as written, and the article says what the rest of the file is ("sama persis dengan Bagian 2").
- **How to describe our design:** in general terms, as "a VPN that carries WireGuard over WebSockets", or as something the reader and the writer build together ("yang akan kita bangun").
- **Check before handing over:** search the article for package names, `github.com`, internal paths and our default values.

## Language and tone

- **Language:** Bahasa Indonesia, including titles, captions and the text inside diagrams.
- **Reader:** addressed as "kamu"; the writer is "saya". Use "kita" for building something together ("yang akan kita bangun").
- **Foreign terms stay foreign.** Technical terms keep their original form, usually English, untranslated and with no Indonesian equivalent next to them. Write "tunnel", not "terowongan" or "terowongan (tunnel)".
- **Everyday words stay Indonesian:** paket, jaringan, alamat, kunci, and Indonesian spellings of borrowed words such as enkripsi and autentikasi.
- **The wordlist decides.** [foreign_terms_wordlist.md](foreign_terms_wordlist.md) lists every term decided so far: what to write, what not to write, and the forms with suffixes. Check every line of an article against it on each revision, not only the lines that changed. Add each new term there; when a term could go either way, ask the user.
- **Code, commands and output:** stay as they are, in code blocks.

## Series

- **Title:** `[Seri <Nama Seri> Bagian <N>] <Judul>`, e.g. "[Seri Membuat VPN Sendiri Bagian 1] Apa itu VPN?".
- **Opening:** each part starts by saying what the series builds and what this part covers.
- **Closing:** each part ends with `## Berikutnya dalam seri ini`, a short teaser for the next part. Update the teaser when the plan changes. The last part of a series ends with `## Akhir seri <Nama Seri>` instead.

Current series:

- **Membuat VPN Sendiri** (`create-own-vpn/`). It is based on our own VPN work, which the articles never name (see "Educational only").
  - Bagian 1, "Apa itu VPN (Virtual Private Network) ?": written, in Indonesian. It ends with the language (Go, and why) and the components needed, and promises that Bagian 2 starts writing code with the delivery path, WireGuard over WebSocket through a relay.
  - Bagian 2, "Membawa WireGuard lewat WebSocket dan relay": written, in Indonesian. It covers why WebSocket and its costs, the anatomy of the delivery path, the message format, a relay and a WebSocket Bind for wireguard-go, and a test of two members over netstack.
    - The code was written fresh for the article, in a scratch module called `vpnku`, and tested before it went in: `go vet`, `go test` 20 times, and `-race` in Docker.
    - The article's code blocks were extracted and diffed against the tested files.
    - The teaser promises Bagian 3: a real virtual network card (TUN and Wintun), addresses and routes, two real machines, then proof of key ownership at the relay.
  - Bagian 3, "Menjalankan VPN dengan virtual network card sungguhan": written, in Indonesian.
    - It covers netstack against a real TUN, the OS anatomy (TUN device, prefix, route, MTU, the Windows firewall), `genkey`, the member program with `os_linux.go` and `os_windows.go`, the relay on a VPS behind Caddy, a two-machine try-out, and the limits.
    - Verified on Linux in Docker: a relay, Caddy as reverse proxy, and two members on real `/dev/net/tun`. Ping both ways worked, as did HTTP over the VPN; the route and MTU 1420 were set. A relay restart stopped ping, as the limits section says.
    - The ping and `ip` output quoted in the article comes from that run, and says so.
    - Windows is **not yet run**: `os_windows.go` (Wintun, netsh, firewall rule) passes `go vet` and builds, but needs an elevated terminal. Run it once before publishing.
    - The teaser promises Bagian 4: proof of private-key ownership at the relay, and a member list the relay hands out.
  - Bagian 4, "Membuktikan kepemilikan kunci dan membagikan daftar client": written, in Indonesian.
    - It covers why the relay needs proof, not a claim, and why the proof runs both ways: a fake relay could slip an attacker into the peer list.
    - It compares three options (a shared password, a token per member, proof from the WireGuard key) and explains the anatomy: shared secret by X25519, nonce, HMAC, label.
    - It covers the five-step mutual proof, member list and addresses from the relay as a JSON text message (text for control, binary for data), the code (`proof`, `relay`, `cmd/relay` with `relay.json`, the changed Bind, `cmd/client`), the tests, and the limits.
    - The code lives in the scratch module `vpnku4`, a copy of `vpnku`, so the Part 2 and 3 code stays as published.
    - Tested: four tests (registered members, stranger, intruder with A's key, fake relay), `-count=10`, and `-race` in Docker.
    - On real TUN in Docker: relay, Caddy, two members and a stranger. A and B got their addresses and one peer each from the relay and pinged both ways. The stranger was refused with "bukan anggota" (now "bukan client terdaftar", see the rename below).
    - The article's code blocks were checked against the tested files: full files are equal, excerpts are substrings.
    - Windows is still not run (same `os_windows.go` as Bagian 3).
    - The teaser promises Bagian 5: reconnect, live member-list updates, and a queue per member at the relay.
  - The series is complete at nine parts (plan agreed 2026-10-11). Bagian 5 to 9 were written on 2026-10-11, each from a scratch module `vpnku5` … `vpnku9`, a copy of the one before.
    - Scratch modules live in the session scratchpad and are gone afterwards. The article code blocks are the record: `vpnku4` was rebuilt from Bagian 2 to 4 and its blocks matched again.
    - Every part's code blocks were filled from the tested files by script and checked: full files equal, excerpts substrings.
    - Tests ran `-count=20` on Windows and with `-race` (in WSL Ubuntu for Bagian 5 and 6, then on Windows with the msys64 gcc).
    - Docker Desktop failed on 2026-10-11, so the real-TUN runs for Bagian 5 to 7 used WSL Ubuntu as root with network namespaces and a bridge (`192.0.2.0/24`). The user then asked not to use WSL for article work, so Bagian 8 and 9 have `go test` only.
  - Bagian 5, "Membuat VPN yang tahan banting": written.
    - It covers why the connection to the relay breaks, and why TCP keepalive and WireGuard's own retries are not enough.
    - It builds a Bind that reconnects inside its receive function: a WebSocket ping every 15 s, 10 s per attempt, gaps from 1 s doubling to 30 s.
    - The relay re-reads `relay.json` every 2 s and sends the full member list; members add and remove peers without resetting kept sessions; the relay keeps a queue of 256 messages per member, with a 10 s write limit.
    - Tested: 7 tests. TestClientLambat was also run against the Bagian 4 relay and fails there, as it should.
    - Real TUN (WSL): relay restart, a silent 40 s cut (found after 17 s), a member added and one removed. The quoted log lines and ping counts come from that run.
  - Bagian 6, "Menambah client VPN dengan undangan sekali pakai": written.
    - It compares three ways in (admin makes the key, approve on first connect, one-time invite) and picks the invite: relay URL, relay public key and a 32-byte token, base64 with a `vpnku-` prefix. The relay keeps only the token's SHA-256, valid 24 hours.
    - New: `relay init|run|undang|keluarkan|daftar`, `client gabung`, `POST /gabung`, member names, the next free address (skipping network, broadcast and the address before broadcast), and safe updates of `relay.json` with a `.lock` file and rename.
    - Tested: 5 tests, including 20 concurrent writers. Real TUN (WSL): init, two joins, a reused invite refused, `keluarkan` cut the member within 2 s.
  - Bagian 7, "Menjangkau client VPN lewat nama": written.
    - Domain `vpn.internal` (ICANN reserved `.internal` on 2024-07-29; `.local` is mDNS, RFC 6762). Each member answers DNS itself, inside the tunnel, at the address before broadcast (`10.10.0.254`), by wrapping the TUN device. No port 53 is opened.
    - OS split DNS: `resolvectl` on Linux (`~vpn.internal`, `default-route false`), an NRPT rule on Windows. `nslookup` ignores NRPT (Microsoft Networking Blog, 2026-01-08).
    - Tested: 3 `names` tests and a netstack test by name. Real TUN (WSL): `dig` answers, `resolvectl status` and query, `example.com` unaffected.
    - Windows (NRPT) is **not run**.
  - Bagian 8, "Menjalankan relay VPN tanpa server sendiri": written.
    - It compares VPS + Caddy, a tunnel service (Cloudflare quick tunnel, Microsoft dev tunnels) and a container service (Cloud Run), with sourced limits and prices. The Cloud Run figure, about US$44 a month, is computed from the listed us-central1 prices.
    - Code: the relay's `-renew` asks members to open a new connection before the front cuts the old one; the old one gets 10 s of grace; `PORT` is honoured. Storage outside the container is described, not built.
    - Tested: TestPerbaruiKoneksi with a proxy that cuts every connection after 1 s; it fails without renewal. No real tunnel or Cloud Run run.
  - Bagian 9, "Merawat VPN dan menutup seri": written, the last part.
    - It covers starting on boot (systemd unit, `schtasks /sc onstart /ru System`), the member waiting for the relay unless rejected, `wintun.dll` embedded with `go:embed`, builds for Raspberry Pi (`arm64`, `arm` with `GOARM=6`), and self-update from HTTPS with `SHA256SUMS` and rename.
    - It closes with the series recap, the costs of the whole design, and when to choose plain WireGuard, Tailscale, Headscale or ZeroTier.
    - Tested: TestMulaiSebelumRelay and 4 `update` tests. All four release files were cross-built, `-version` printed `v1.0.0`, and replacing a running `.exe` was checked on Windows.
    - **Not run:** the systemd unit, the scheduled task and the embedded Wintun need administrator rights.
  - Wording revised on 2026-10-11, at the user's request.
    - A design's cost is "kelemahan" or "hal yang dikorbankan", not "harga"; the closing sections are "Kelemahan VPN versi …".
    - "anggota" became "client" everywhere: prose, titles and file names of Bagian 4, 6 and 7, diagrams, and code (`cmd/client`, `client.json`, "vpnku client", "bukan client terdaftar", test names). The relay stays "relay", introduced as the server its clients connect to. Go identifiers were already English (`Member`) and were kept.
    - The modules `vpnku2` … `vpnku9` were renamed the same way and passed `go vet` (Windows and Linux), builds for linux amd64, arm64 and arm, `go test -count=20` and `-race` on Windows. The `go test -v` output in the articles was rerun.
    - The real-TUN transcripts in Bagian 4 to 6 (Docker and WSL) were edited for the rename only, not rerun: the binary name, the "client A" labels and the refusal message.
  - Published on Medium as `@archetipe`: all nine parts are in its Published tab (read 2026-10-24). Bagian 1 is https://medium.com/@archetipe/seri-membuat-vpn-sendiri-bagian-1-apa-itu-vpn-virtual-private-network-d83936f629a5, and the others follow the same pattern, `medium.com/@archetipe/<slug of the full title>-<id>` (the id is Medium's, so read it from that tab).
  - On Threads, Bagian 1 became an eight-post thread, [threads/bagian-1-apa-itu-vpn.md](create-own-vpn/threads/bagian-1-apa-itu-vpn.md). It has the topic VPN, the two diagrams "without and with VPN" and "packet inside a packet", and the Medium link in its last post. It was scheduled on 2026-10-24 with `san_remote_apps threads post` for 2026-10-25 19:00 WIB (see "Publishing to Threads").
  - The series recap, [threads/rekap-seri.md](create-own-vpn/threads/rekap-seri.md), is eight posts mostly in Bagian 9's own words. It covers the problem and the relay answer with the overview diagram, the nine parts in three posts, the weaknesses, and when to choose WireGuard, Tailscale, Headscale or ZeroTier, then links to Bagian 1 and the Medium profile. It was scheduled for 2026-10-26 19:00 WIB.
  - Drafted and scheduled on LinkedIn on 2026-10-14 with `san_linkedin -profile basic`, one part a day: Oct 15–23 at 09:00 WIB, ids `7515830836538040320`, `7515832029804945409`, `7515832943517540352`, `7515834013509455872`, `7515834958448377856`, `7515835921230139392`, `7515836864059215872`, `7515837747853451264`, `7515838601587232768`. Each has its first image as cover and its subtitle as the post's text (see "Publishing to LinkedIn").
- **Membuat Radio Live 24 Jam** (`create-live-radio/`), five parts written on 2026-10-13. It is based on our 24/7 music stream on a Raspberry Pi, which the articles never name; the program in the articles is `radioku`.
  - The code was written fresh in scratch modules `radioku2` … `radioku5` (Go 1.25, standard library only), each a copy of the one before. The article code blocks were filled from the tested files by script and checked: 13 full files, 25 excerpts.
  - Tested on Windows: `go vet`, `go test`, `-race` (msys64 gcc), builds for linux arm64 and arm (`GOARM=7`). The ffmpeg commands in Bagian 1 were run with ffmpeg 7.1, and their `ffprobe` output is quoted.
  - Bagian 1, "Apa itu radio live 24 jam di YouTube?": what a 24/7 live radio is and costs, its anatomy, keyframes, YouTube's encoder advice (720p30 H.264 minimum 3 Mbit/s, CBR, keyframe 2 s, AAC 128k 44.1 kHz), why the bitrate is capped rather than padded (measured ~150 kbit/s still picture vs ~3060 kbit/s padded, ~49 GB vs ~990 GB a month), where to run it, ffmpeg vs OBS, Go, and a first one-command stream.
  - Bagian 2, "Memutar musik tanpa henti dengan Go dan ffmpeg": one encoder fed through stdin; the feeder writes sound on the clock with silence. Experiments behind it: output stalls while sound stops; `-probesize 32 -analyzeduration 0` (start ~1.6 s vs ~10 s); `-shortest` with its default 10 s buffer blocks writes up to 11 s, so `-shortest_buf_duration 0.5` (real time over 60 s, exit 1.7 s after stdin closes). Closing stdin is the portable stop.
  - Bagian 3, "Menulis teks live di atas video": drawtext with `reload=1`, one file per colour, background from HTML via headless Edge.
    - **Windows does not work** for the live text: ffmpeg fails with "Permission denied" when it opens a file during a rename (also with `os.Root.Rename`'s POSIX rename), and in-place writes clash with its memory mapping. The article says so, and `TestSiaranKeFile` skips on Windows.
    - The live-text integration test has **not run on Linux** (no Docker, WSL not used for article work, the Pi busy streaming). Run it on Linux before publishing.
    - The screenshots are single frames drawn with the same filter from fixed text files.
  - Bagian 4, "Menyapa penonton dari live chat": the official YouTube Data API, not the unofficial chat-window reading our stream uses, for its stability and YouTube's terms. A quota budget of 1,600 base reads (every 54 s) plus 300 extra reads for 2 minutes after a comment (simulated: 1,600 quiet, 1,898 busy). Tested against a fake API only; **not run against real YouTube**, and whether an API key alone reads public chats rests on a community source.
  - Bagian 5, "Menjalankan radio di Raspberry Pi dan menutup seri": encoder chosen by trying, speed measured from `-progress`, `/dev/shm`, cross builds, cron `@reboot` with `jalan.sh` (tested with msys64 `sh` and `flock` and a fake program). The Pi 3B+ numbers (0.92x at 30 fps, 1.00x at 24 fps, 600 MHz under a weak power supply, `throttled=0x50005`) come from our running stream. **The article's program has not run on a Pi.**
  - Drafted and scheduled on Medium on 2026-10-13 with `san_medium -profile basic`, one part a day after the VPN series: Oct 21–25 at 09:00 WIB, ids `82e7a0195ef2`, `a168392511dd`, `8b573689e3d0`, `f023bc5cbb6d`, `b01d427bcadc`. Topics Programming, Golang, Ffmpeg (Medium's spelling), YouTube; "Raspberry Pi" was added first and then taken off at the user's request with `schedule -remove-topic`, keeping the times.
    - `draft -at` with five topics stopped at the fifth ("waited 10s for the topic YouTube"), although all five were saved: Medium removes the topic box once a story has five topics, and the tool found the chips through that box. `topics()` in `editor.js` now looks on the whole page when the box is gone (not yet run with five topics). A `schedule` run straight after that failure also timed out on the date picker; on its own it worked.
  - Drafted and scheduled on LinkedIn on 2026-10-14 with `san_linkedin -profile basic`, one part a day after the VPN series: Oct 24–28 at 09:00 WIB, ids `7515839500716032000`, `7515840541020868608`, `7515842124920262656`, `7515843167586353152`, `7515844270306652161`. Cover and post text as for the VPN series.
- **Membuat Message Broker Sendiri** (`membuat-message-broker-sendiri/`), six parts approved by the user on 2026-11-07, all written on 2026-11-07 (Bagian 1 to 3 first, then Bagian 4 to 6 from the first writer's notes). The series is complete. It keeps the promise at the end of the standalone message broker article below. It is based on our own broker, which the articles never name; the program in the articles is `brokerku`, with `pembaca` as the example subscriber.
  - The code was written fresh in scratch modules `brokerku1` … `brokerku6` (Go 1.25, standard library only), each a copy of the one before, in the scratchpad's `broker-series/` with a `NOTES.md`. The article code blocks were filled from the tested files by script and checked: 10 full files and 7 excerpts in Bagian 1 to 3, 14 full files and 22 excerpts in Bagian 4 to 6.
  - Tested on Windows: `gofmt -l`, `go vet`, `go test -count=20` and `-race` (msys64 gcc; `-race -count=5` for Bagian 4 to 6) for all six modules. The test, benchmark and try-out output quoted in the articles comes from those runs, on an AMD Ryzen 7 5700U laptop.
  - Bagian 1, "Protokol sendiri atau AMQP, lalu menyimpan pesan di log": one log per topic and one read position per subscriber against RabbitMQ's copy per queue; AMQP 0-9-1 (6 classes and 53 methods counted from the spec XML, the connection handshake, four frame types) against our own protocol of four HTTP addresses; why a log; the record (24-byte header, CRC-32C); `write` against `fsync` (measured ~3.6 µs against ~470 µs per message), so `fsync` once a second; torn writes cut off when the log opens.
  - Bagian 2, "Mengingat posisi baca setiap subscriber": where read positions live (Kafka's internal topic; JSON and rename, fixed slots with `WriteAt`, or mmap, measured ~2.8 µs against ~2.8 ns per 8-byte write), slots chosen for control (mmap's `msync`, `SIGBUS`, no `syscall.Mmap` on Windows); the metadata files (128- and 512-byte slots); logs `fsync`ed before metadata every second; recovery when a position is behind or ahead of the log's end; IDs reserved in blocks of 1,000 so no ID is used twice after a crash.
  - Bagian 3, "Subscriber yang menarik pesannya sendiri": push against pull (Kafka's docs); one HTTP/2 request as the pull stream (the request is the hello, messages in the response body, acks in the request body, HTTP/2 without TLS on the HTTP/1.1 port since Go 1.24) against WebSocket and two requests; one message in flight (measured ~140 µs per message and ack, about 7,000 a second per subscriber); ack timeout 30 s as NATS's AckWait; one stream per subscriber (`409`) with HTTP/2 pings at 15 s plus 15 s; one delivery loop, kept for the webhooks of Bagian 4; the pull client, with the `context.AfterFunc` fix for Go's HTTP/2 transport, which does not watch `ctx` while the request body is empty; the `brokerku` and `pembaca` programs; a try-out on Windows with `curl`, whose logs are quoted.
  - The teaser promises Bagian 4: webhook subscribers and retry, 1 s doubling to at most 5 min and skipped after 10 attempts; retry on timeouts, broken connections, 5xx, 408 and 429, skip on other statuses; whether the same limit should apply to pull streams; and why one slow webhook can hold up other subscribers, for Bagian 5.
  - Bagian 4, "Webhook dan percobaan ulang dengan jeda yang makin panjang": webhook subscribers (`POST` with the message data as body, `Brokerku-Id`, `-Topic`, `-Time` headers), a 5 s timeout (GitHub's 10 s, AWS's advice), redirects not followed (Go turns `POST` into `GET` on 301 to 303); retry on timeouts, failed connections, 5xx, 408 and 429, skip other statuses (RFC 9110, RFC 6585, Google Cloud Storage; Stripe retries every non-2xx); idempotent webhooks; waits from 1 s doubling to at most 5 min, skipped at the 10th failure (the longest wait used is 4 min 16 s, about 8.5 min in all; the same first numbers as Google Cloud Storage's C++ library); no jitter, named as a weakness; why give up (NATS MaxDeliver -1, RabbitMQ 4.0's delivery limit 20, GitHub's no automatic redelivery); retry state in the subscriber slot (bytes 140 to 405) so it survives a restart; the same limit for pull streams (an ack timeout counts as a failure); one webhook sender, so a slow webhook holds up the other webhooks (8 s in the try-out) but not pull streams.
    - Tested: 6 new tests (wait schedule, order, retry, each failure class, a restart mid-retry, a pull stream skipped after the limit). Try-out on 127.0.0.1 with three `penerima` webhooks (fail 3 times, normal, always 400) and `pembaca`; the default schedule was seen for the first 4 attempts only.
    - The teaser promises Bagian 5: a worker pool, order kept per subscriber, fairness when every worker is busy, and a measurement of 1, 2, 4 and 8 workers.
  - Bagian 5, "Worker pool agar webhook yang lambat tidak menahan subscriber lain": head-of-line blocking (RFC 9113 on HTTP/1.1 pipelining); a worker pool against a goroutine per subscriber; `Options.Workers`, default 1, and `-workers`; order kept by at most one worker per subscriber (Kafka's per-partition order against Stripe's no ordering); each pass starts at the first subscriber that got no worker (against a random start or a waiting queue); pull streams never wait for webhooks; a benchmark of 8 webhooks at 10 ms each (about 85.8, 43.3, 22.0 and 12.2 ms per message for 1, 2, 4 and 8 workers); Go's 2 idle connections per host.
    - Tested: 4 new tests and the benchmark. TestGiliran was also run against the Bagian 4 code, where it fails as it should. Its first version was flaky under repeated runs and was redesigned with a gate; it then passed `-count=300` and `-race -count=100`. Try-out: the same webhooks with a 4 s `stok`, on the Bagian 4 broker and on Bagian 5 with 1 and 2 workers.
    - The teaser promises Bagian 6, the last part: the three ways to run the broker, the recap, the weaknesses, and when RabbitMQ, NATS or Kafka is better.
  - Bagian 6, "Menjalankan broker dan menutup seri": the same package embedded (`contoh/tertanam`, `Publish` as a function call), mounted under `/broker/` in an application's own HTTP server with `http.StripPrefix` (`contoh/aplikasi`), and standalone (`brokerku server` plus the CLI commands `topic create`, `subscriber create`, `subscriber list`, `publish`, with `-broker` or `BROKERKU`); `GET /subscribers` with failures and retry time; the series recap; the weaknesses of the whole design (one server without copies, `fsync` once a second, a log that only grows, duplicates, one message at a time per subscriber, no authentication, untried TLS, no folder lock, no dead-letter, routing by topic only, a Go-only pull client, never run on Linux); when RabbitMQ (protocols, quorum queues, delivery limit), NATS (subjects and wildcards, request-reply, JetStream R=3) or Kafka (partitions, retention, replication factor 3, Connect and Streams) is better. It ends with `## Akhir seri Membuat Message Broker Sendiri`.
    - Tested: TestPerintah (the CLI against a real broker) and TestDipasangDiServerAplikasi. Try-out of all three ways on 127.0.0.1 with the built programs, whose output is quoted.
  - **Not run:** Linux (everything ran on Windows; mmap on Linux comes from the man pages and `go doc` only), a real power cut (a crash is simulated by copying a running data folder and by cutting the log's end), HTTP/2 over TLS (only HTTP/2 without TLS was run), a pull client or a webhook across a real network (everything ran on 127.0.0.1), an `https` webhook, the full default retry schedule in real time (tests use short waits), and two programs opening one data folder.
  - On Threads, one thread per part in [threads/](membuat-message-broker-sendiri/threads/): 8, 7 and 8 posts for Bagian 1 to 3 (the longest 377 characters) and 8, 8 and 8 for Bagian 4 to 6 (the longest 410; only dry-run), topic Programming, two or three of the part's diagrams each, and `{{MEDIUM_URL}}` in the last post. Only dry-run so far; nothing is drafted or scheduled.

Standalone articles:

- **"Apa itu message broker, dan kapan kamu membutuhkannya?"** (`message-broker/`), written 2026-10-15.
  - It introduces message brokers before a later series on building one ("Seri Membuat Message Broker Sendiri", now under way; see "Current series"). Its closing section points to that series, and to the series' first question: an existing protocol such as AMQP, or one of our own.
  - It covers the problem (direct calls in an online shop), the broker as a go-between, its anatomy in RabbitMQ's names, one message walked through, the exchange kinds, ack and redelivery, at-most-once and at-least-once against exactly-once, publisher confirms, durability and clusters, prefetch, RabbitMQ vs Kafka vs core NATS, and the weaknesses with simpler alternatives (direct calls, a database table with `SKIP LOCKED`).
  - No code. Facts come from sources opened on 2026-10-15: the RabbitMQ docs (AMQP concepts, confirms with prefetch 100 to 300, queues, streams, the topic tutorial), the Kafka 4.2 design docs and intro, the NATS core docs, the PostgreSQL `SELECT` docs, and Wikipedia for the dates (RabbitMQ 2007, Kafka open-sourced early 2011, NATS 2011).
  - Five diagrams.
  - Drafted and scheduled on 2026-10-15 on profile `basic`, each on the first free day after the radio series, at 09:00 WIB:
    - Medium on Oct 26, id `e028fda38dd6`, topics Programming, Software Architecture, RabbitMQ and Kafka.
    - LinkedIn on Oct 29, id `7516530380879855616`, with the first image as cover and the subtitle as the post's text. "Write article" opened nothing twice, so the tool opened its address, as its README describes.
  - On Threads, as an eight-post thread, [threads/apa-itu-message-broker.md](message-broker/threads/apa-itu-message-broker.md), topic Programming.
    - It covers the online-shop problem, the broker as a go-between, the anatomy, acks and delivery guarantees, RabbitMQ, Kafka and NATS, and the weaknesses with the simpler options.
    - It has three of the article's diagrams, and the Medium link in its last post. The story was checked as still scheduled for Oct 26 09:00 before linking.
    - Scheduled on 2026-10-24 for 2026-10-27 19:00 WIB.
- **"Belajar Blender untuk aset game, dari kubus yang jatuh sampai gerbang yang simetris"** (`blender-aset-game/`), written 2026-10-17 from the user's first day of Blender lessons for game assets (summary in [chat_summary/blender_game_asset_basics.md](../chat_summary/blender_game_asset_basics.md)).
  - It covers why game assets must be light, the origin, rigid body (Active, Passive, the Animated tick), which objects need one, collision shapes, physics in a game engine (Godot's body types and import suffixes), a low-poly stone from an Ico Sphere, and the Mirror modifier, ending with "Kelemahan …".
  - No code. Blender facts were checked in Blender 5.2.2 on 2026-10-17: gravity 9.81, the eight Shape options, Convex Hull chosen when Rigid Body is added from the Physics tab, 80 faces for a default Ico Sphere, Merge on and Clipping off by default, the glTF exporter's Apply Modifiers off by default. Quotes on Mesh and Convex Hull come from the Blender 5.2 manual's Collisions page; Godot names from the Godot 4.7 docs (physics introduction, node type customization using name suffixes).
  - Four screenshots taken from the recordings of the video series in `videos/blender-aset-game/`, and two diagrams.
  - New Blender terms were added to the wordlist without asking the user; check them on review.
  - Drafted and scheduled on 2026-10-17 on profile `basic`, each on the first free day, at 09:00 WIB:
    - Medium on Oct 27, id `bea7cd1cbd1e`, topics Blender, Game Development and 3D Modeling.
    - LinkedIn on Oct 30, id `7516932673391714304`, with the first image as cover and the subtitle as the post's text. "Write article" again opened nothing twice, and the tool opened its address.

## Structure

- **Argument:** articles are written dialectically, as in [dialectical_writing.md](dialectical_writing.md). Each idea is stated, tested against the strongest objection or alternative, and resolved with its conditions and cost. Run its checklist before handing an article over.
- **Title:** `# ` heading, the only H1.
- **Subtitle:** one italic line right under the title; Medium shows it as the subtitle.
- **Headings:** only `##` and `###`. Medium has two heading sizes.
- **Sections:** the first sentence of each one carries its point.
- **Paragraphs:** at most three sentences. Keep sentences short and words plain.
- **Lists:**
  - Bullets for parallel items, numbers for steps.
  - No nested lists and no tables: Medium supports neither. Turn a table into a list, or into a diagram.
- **Code:** fenced blocks with a language tag. Medium shows them without colours.

## Facts

- **Sources:** facts come from the project docs (pull them with `knowledge_explain`), from the code itself, or from a source that was actually opened. Never invent a number, a date or a result. What comes from our docs or code is told as general knowledge, never cited (see "Educational only").
- **Statistics:** figures from BPS or APJII quoted through news coverage are flagged as such.
- **State of the work:** what is unverified or not done yet is stated plainly, as it stands in the design docs. Check it again before the user publishes.
- **Example addresses:**
  - private ones: generic, such as `10.10.0.x`, never our defaults
  - public ones from the documentation ranges, never real hosts: `192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24`

## Diagrams

Medium takes images, not Markdown diagrams. Draw each one as SVG, render it to PNG, and keep both in `assets/`.

- **Purpose:** a diagram earns its place when the content has a shape: a packet layout, an architecture, a flow. A list of facts stays text.
- **Title:** the first line states the point ("Paket VPN adalah paket di dalam paket lain"), not the topic. A quiet subtitle explains how to read it.
- **Frame:** `viewBox="0 0 760 H"` with a 24-unit margin, drawn at 2× (`width="1520"`) so the PNG stays sharp on Medium.
- **Font:** `-apple-system, 'Segoe UI', Helvetica, Arial, sans-serif`. Title 15 at weight 600, labels 12 to 13, notes 11.5.
- **Line breaks:** SVG does not wrap text, so break long lines yourself and check that each one fits.
- **Colours** (fixed, on white):

  | Role | Colour |
  |---|---|
  | text | `#1f1f1f` |
  | quiet text | `#5f5f5f` |
  | borders and arrows | `#a8a69c` |
  | box tint | `#f1f0eb` |
  | accent | `#2f76d6` (fills at 0.07–0.14 opacity) |
  | background | `#ffffff` |

  Use one accent per diagram, on the thing the title is about.
- **Drawing order:** filled containers first, connectors after, so arrows stay visible.
- **In the article:** alt text describes what the picture shows, in at most 500 characters (Medium keeps no more, and the draft tool refuses a longer one). An italic caption follows on the next line:

  ```markdown
  ![Dua baris: ...apa yang digambar...](assets/vpn-packet-inside-a-packet.png)

  *Apa yang dikirim aplikasi, dan apa yang dilihat jaringan.*
  ```

Render with headless Edge, using a profile folder of its own in the scratchpad. Then look at the PNG before using it, and check that no `msedge.exe` is left running.

```sh
"/c/Program Files (x86)/Microsoft/Edge/Application/msedge.exe" --headless=new --disable-gpu \
  --hide-scrollbars --user-data-dir="<scratchpad>\edge-shot" --window-size=1520,<2×H> \
  --screenshot='D:\wargasipil\san_knowledge\docs\articles\<topic>\assets\<name>.png' \
  "file:///D:/wargasipil/san_knowledge/docs/articles/<topic>/assets/<name>.svg"
```

## Publishing to Medium

Medium no longer issues API tokens. `san_remote_apps medium` (golang/apps/san_remote_apps) makes the draft instead by driving Medium's own editor in the user's own Chrome, which is signed in as @archetipe. The old chromedp tool `san_medium` was removed on 2026-11-02 (the user: "don't use old tools, use San remote"); it is in git history. Publishing stays with the user, or is scheduled with `--at` after the user approves.

1. `san_remote_apps medium status` checks the account (`serve` must be running; see [social_posting.md](../social_posting.md)).
2. `san_remote_apps medium draft --dry-run <article.md>` shows how the article will be cut. Then `san_remote_apps medium draft <article.md>` writes the new draft, uploads each image from `assets/` with its alt text and caption, and prints the draft's URL. With `--at "2026-11-24 09:00" --topic <t>` it also schedules it.
3. `san_remote_apps medium scheduled` lists what is waiting; `unschedule <id>` keeps it as a draft.

Write drafts one at a time, and keep Chrome on screen while one is written.

By hand, as before: open the article in VS Code, press `Ctrl+Shift+V` for the preview, then select all of the preview, copy it, and paste it into a new Medium story. Medium does not convert pasted Markdown, but it keeps the formatting of pasted HTML. Then upload each PNG from `assets/` where its image appears; pasted images do not come through.

## Publishing to LinkedIn

`san_remote_apps linkedin` does the same for LinkedIn articles, through LinkedIn's article editor in the user's own Chrome (signed in as Heri Santoso); see [San Remote Apps' docs](../../golang/apps/san_remote_apps/docs/readme.md#linkedin). The old chromedp tool `san_linkedin` was removed on 2026-11-02 and is in git history.

1. `san_remote_apps linkedin draft --dry-run <article.md>` shows how the article will be cut.
2. `san_remote_apps linkedin draft --cover <image> --at "2026-11-20 09:00" --text "<post text>" <article.md>` writes the draft, uploads the cover and each image with its alt text and caption, and schedules it. Without `--at` it stays a draft.
3. `san_remote_apps linkedin scheduled` lists what is waiting; `unschedule "<title>"` moves an article back to the drafts.

How the article changes on LinkedIn:

- LinkedIn has no subtitle field, so the italic line under the title opens the body in italics.
- Inline code becomes plain text when LinkedIn saves, and code blocks lose their language.
- The cover is up to us; both series use each article's first image. The post that shares the article carries the subtitle as its text.
- Times are on the quarter hour, in the zone LinkedIn takes from the profile's location (Western Indonesia Time).

## Publishing to Threads

An article goes to Threads as a thread that leads to it, not as the article itself: a post holds at most 500 characters. `golang/apps/san_remote_apps` schedules the thread through the user's own Chrome (`san_remote_apps threads`; its [docs/readme.md](../../golang/apps/san_remote_apps/docs/readme.md#threads) has the details).

- **The thread file** sits next to its article in `<topic>/threads/`, named after the part: `create-own-vpn/threads/bagian-1-apa-itu-vpn.md`.
  - Its frontmatter holds `at:` and `topic:`, the first post's topic, which Threads must suggest.
  - Posts are separated by lines holding only `---`. Diagrams come from the article's `assets/` as `![](../assets/<name>.png)`.
- **The content:**
  - About 6–8 posts: a hook, the article's main points in the article's own words and facts, one or two of its diagrams, then a last post that names the series and links to the article on Medium.
  - Indonesian, foreign terms as in the wordlist, no emoji, no hashtags in the text (the topic is the tag), and educational only, as the article is.
- **No AI label.** The articles are the user's own ideas (the user, 2026-10-24).
- **The steps:**
  1. `threads post --dry-run <file>` shows each post and its length.
  2. The user approves the text and the time.
  3. `threads post <file>` schedules it.
  4. `threads scheduled` lists what is waiting.
- **Code** is not posted: Threads has no code formatting. The code-heavy parts of a series become a link, or one recap thread.

## Knowledge graph

`docs/articles/` is tracked. Ask the user before syncing after article edits (CLAUDE.md, "Research workflow").
