# Journal

One entry per decision, newest first. Every entry gives the date, the question,
the answer, the reason, and who decided.

## 2026-12-12 — squeak runs under launchd

**Question:** How should squeak stay up on Leo's Mac?
**Answer:** As the launchd agent `nz.liu.squeak`, from
`~/Library/LaunchAgents/nz.liu.squeak.plist`, with `RunAtLoad` and `KeepAlive`
both true and `ThrottleInterval` 10. `WorkingDirectory` is this repo and
`ProgramArguments` is the absolute path to `./squeak`, so it reads the same
`.env` as before: `TELEGRAM_API_URL=http://127.0.0.1:8081` and the 2 GiB cap.
The log is `~/Library/Logs/squeak.log`. Stop it with
`launchctl bootout gui/$(id -u)/nz.liu.squeak`, start it with
`launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/nz.liu.squeak.plist`,
and restart it with `launchctl kickstart -k gui/$(id -u)/nz.liu.squeak`.
**Reason:** The hand-started `nohup` instance died on reboot and on a crash,
and one had run 6 h 40 min with no one to start it again. **The `nohup` line is
replaced: do not start squeak by hand.** launchd starts it at login and starts
it again if it exits. It needs `nz.liu.telegram-bot-api` up for the 2 GiB cap.
**Decided by:** Leo

## 2026-12-12 — No live text while transcribing

**Question:** Should the reply message show the text while a file is still
being transcribed?
**Answer:** No. The progress message stays as it is (`Processing: …`, or
`Transcribing…` with Hex) until the whole text is ready.
**Reason:** Hex transcribes in one call and prints nothing before it ends, so
there is no partial text to show. The split of a long result already works, and
Leo does not want the extra edits.
**Decided by:** Leo

## 2026-12-12 — Local Bot API files come from the disk

**Question:** Why did a voice note fail with `download failed: 404 Not Found`
when the bot talked to the local Bot API server?
**Answer:** With `--local`, the server names an absolute path on its own disk
and does not serve `/file/bot<token>/…` over HTTP, so `download` reads that
path directly, and waits until the server has written the whole file.
**Reason:** The link the Bot API client builds answers 404 for every path form
on this server, so no file could ever arrive while `TELEGRAM_API_URL` was set.
The wait keeps a half-written file from being transcribed.
**Decided by:** Leo

## 2026-12-12 — The Bot API server binds to loopback only

**Question:** Which address should the local Bot API server listen on?
**Answer:** `127.0.0.1` only, through `--http-ip-address=127.0.0.1` in
`bin/start-bot-api.sh`.
**Reason:** The default bind is `*:8081`, so any host on Leo's network could
reach a server that holds the bot's api credentials and serves files.
**Decided by:** Leo

## 2026-12-11 — Local Bot API server as a watched agent

**Question:** How should the local Bot API server start on this Mac, with the
api_id and api_hash kept out of chat?
**Answer:** Prebuilt binary at `~/bin/telegram-bot-api`, the two values in
`~/.config/squeak/botapi.env` (mode 600), a guard script
`bin/start-bot-api.sh`, and a launchd agent `nz.liu.telegram-bot-api` with
`RunAtLoad` and `KeepAlive`.
**Reason:** Leo fills the two values himself, so no secret goes through chat.
The guard exits 1 with one clear line while the values are empty, which is why
the agent is not loaded yet: launchd would restart it every 10 s for nothing.
**Decided by:** Leo

## 2026-12-10 — Prebuilt local Bot API server

**Question:** How should the local Bot API server be run for testing?
**Answer:** Prebuilt macOS arm64 binary from SwissCore92/telegram-bot-api-bin
v10.3, checked by sha256, with compile-from-source kept as a footnote.
**Reason:** No Docker and no compile step, so the large-file path is tested in
minutes. Docs and `TESTING.md` only; no code behaviour changed.
**Decided by:** Leo

## 2026-12-10 — The 20 MB file limit

**Question:** Should squeak drop the 20 MB limit on files from Telegram?
**Answer:** Yes. Raise the cap to 2 GiB when `TELEGRAM_API_URL` is set, and
stream every download to a temporary file on disk.
**Reason:** The limit blocks sending video. The public API keeps its 20 MB, a
set API URL is trusted with 2 GiB, and the temp file is deleted after the job.
**Decided by:** Leo

Earlier decisions, from git history (five lines):

- 2026-12-10 · Explicit engine config: `TRANSCRIBE_ENGINE`, `HEX_BIN` and `WHISPER_URL` are checked, no auto choice · Leo · c402e51
- 2026-12-10 · Engine-specific reply: the empty model list names the setting of the engine in use · Leo · 6aa80d0
- 2026-12-10 · Startup checks: every setting is checked, and all problems come in one message · Leo · a276bc6
