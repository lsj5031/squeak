# Testing squeak by hand

Run these steps in this order on a Mac. Each step says what you should see.

1. **Build.** `go build -o squeak .` → no output, and `./squeak` exists.
2. **Minimal `.env`.** Copy `.env.example` to `.env` and keep only
   `TELEGRAM_TOKEN`, `ALLOWED_UIDS`, `TRANSCRIBE_ENGINE=hex` and
   `HEX_BIN=/opt/homebrew/bin/hex`. There is no auto-detect: with no engine and
   no path, startup fails, by design.
3. **Public API.** `./squeak` → a start line with `telegram_api=` empty and
   `max_file_bytes=20971520`. Send a short voice note → a "Transcribing…"
   message that becomes text, ending with `File size: …`.
4. **Local server.** Start `telegram-bot-api` as the README shows (the prebuilt
   binary, port 8081). Set `TELEGRAM_API_URL=http://127.0.0.1:8081` in `.env`
   and start `./squeak` again → the start line shows that URL and
   `max_file_bytes=2147483648`.
5. **Large video.** Send a video over 20 MB → it is transcribed, and the reply
   ends with `File size: … MB`. On the public API (step 3) the same file gets
   `That file is too big for the Bot API (20 MB). Use the local Bot API server.`
6. **Expected failure.** Set `HEX_BIN=/nope/hex`, then start → exit code 1, and
   one error line names `HEX_BIN`. Now also clear `TRANSCRIBE_ENGINE` → the
   same exit, with every problem in one message.
7. **Stop.** Ctrl+C → `squeak stopped`.

## Start the local Bot API server

Step 4 needs this server. Set it up once:

1. Fill `API_ID` and `API_HASH` in `~/.config/squeak/botapi.env` (from
   https://my.telegram.org). Never commit or paste these two values.
2. `launchctl bootstrap gui/501 ~/Library/LaunchAgents/nz.liu.telegram-bot-api.plist`
   → no output. The server listens on port 8081 and restarts if it stops. Its
   log is `~/Library/Logs/squeak/botapi.log`.
3. `curl -s http://127.0.0.1:8081` → an answer, not a connection error. Check the
   bind with `lsof -nP -iTCP:8081 -sTCP:LISTEN` → `TCP 127.0.0.1:8081 (LISTEN)`,
   never `*:8081`.
4. Add `TELEGRAM_API_URL=http://127.0.0.1:8081` to `.env`, then restart squeak
   with `launchctl kickstart -k gui/$(id -u)/nz.liu.squeak`. Do not use `nohup`:
   launchd owns it now (see `docs/journal.md`). Only then is the 2 GiB cap
   active: the start line in `~/Library/Logs/squeak.log` shows
   `max_file_bytes=2147483648`.

Until both values are set, the agent prints
`botapi.env: API_ID and API_HASH must be set` and exits 1, so do not load it
before the file is filled.
