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
