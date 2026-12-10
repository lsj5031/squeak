# squeak

A Telegram bot that transcribes voice messages, audio files and video files
with a [Faster Whisper Server](https://github.com/fedirz/faster-whisper-server)
or with [Hex](https://github.com/anomalyco/hex) on the same machine.
One static binary: no Python, no pip, no ffmpeg, no Docker.

## Install

Download a binary from the [releases page](https://github.com/lsj5031/squeak/releases)
for linux, macOS or Windows (amd64 and arm64), unpack it, and run it. The
archive names are `squeak_<version>_<os>_<arch>.tar.gz`, and `.zip` on Windows.
Each release also has a `sha256sums.txt` you can check the download against.

```bash
./squeak
```

Or install with Go 1.24 or newer. The pinned toolchain in `go.mod` is
downloaded for you:

```bash
go install github.com/lsj5031/squeak@latest
```

## Configure

squeak reads these environment variables, and also a `.env` file in the
working directory, so an existing WhisperSqueak `.env` keeps working:

| Variable | Required | Default | Description |
|---|---|---|---|
| `TELEGRAM_TOKEN` | Yes | - | Bot token from [@BotFather](https://t.me/BotFather). It must look like `123456789:AA...` |
| `ALLOWED_UIDS` | Yes | - | Comma-separated Telegram user IDs that may use the bot. Every entry must be a positive number, and an empty entry is an error |
| `TRANSCRIBE_ENGINE` | Yes | - | `api` or `hex`, in any case |
| `WHISPER_URL` | When `api` | - | Faster Whisper Server base URL, with `http` or `https` and a host. `/v1` is added when the URL lacks it, with or without a trailing slash |
| `WHISPER_API_KEY` | No | `dummy` | Bearer token for the Whisper server. Set it empty to send no Authorization header |
| `HEX_BIN` | When `hex` | - | Full path to the Hex program. It must name an existing executable file, and there is no `PATH` lookup |
| `SETTINGS_FILE` | No | `user_settings.json` in the squeak folder of your config directory: `~/.config/squeak/` on Linux, `~/Library/Application Support/squeak/` on macOS, `%AppData%\squeak\` on Windows | Where per-user model and language are saved. It must be an absolute path when you set it |
| `TELEGRAM_API_URL` | No | - | URL of a local Bot API server, for files over 20 MB |

There are no hidden choices. Startup checks every value and stops with exit
code 1 if one is missing or malformed. It reports every problem in one message,
so you do not fix them one restart at a time. Only two defaults remain, and both
are harmless:

- `WHISPER_API_KEY` is `dummy`, because a local Whisper server ignores the
  token and the header needs some value.
- `SETTINGS_FILE` points into your config folder, because the file has to live
  somewhere. If the system has no config folder, startup stops and asks you to
  set `SETTINGS_FILE`; it never writes into the working directory.

The default model is `zai-org/GLM-ASR-Nano-2512`. The default language is
auto-detect.

To find your Telegram user ID, message [@userinfobot](https://t.me/userinfobot).

## Transcription engines

squeak can transcribe in two ways. You choose the engine with
`TRANSCRIBE_ENGINE`, which is required. If it is missing or holds any value
other than `api` or `hex`, the bot stops at startup with exit code 1 and says
what to set. There is no automatic choice.

- **`api`** sends the audio to a Whisper server over HTTP. This is the old
  behaviour. It needs `WHISPER_URL`.
- **`hex`** runs the local [Hex](https://github.com/anomalyco/hex) CLI as a
  subprocess. It needs `HEX_BIN`, the path to the `hex` program. The path must
  name an existing executable file. squeak does not look on `PATH`. Nothing is
  downloaded and nothing leaves the machine.

The bot logs one line that shows the engine and the setting it came from:
`slog.Info("transcription engine", "engine", ..., "from", "TRANSCRIBE_ENGINE")`.
The line holds no secrets.

Install the Hex CLI:

```bash
# macOS
brew install --cask anomalyco/tap/hex

# Linux, Windows: get the binary, then set HEX_BIN to its full path
```

In hex mode, `/model` lists the models installed in Hex, with the one Hex has
selected marked, and `/language` lists the languages of the chosen model. A
saved model that is not installed falls back to Hex's selected model, and a
saved language that the model does not support falls back to auto-detect. Each
of these is said once, in the reply. To install a model: `hex model install
<id>`.

In hex mode the model and language go to `hex transcribe <file> --model <id>
--language <code> --json`, and are left out when nothing is chosen so Hex uses
its own selected model. Hex splits long files itself and joins the text with
one space, so squeak passes the whole file once and never chunks it: there is
no chunk overlap to tune, and the bot sends one "Transcribing…" message and
edits it once with the full text.

## Commands

| Command | Description |
|---|---|
| `/start` | Welcome message |
| `/model` | Pick the transcription model from what the server offers |
| `/language` | Pick the input language, or keep auto-detect |
| `/help` | Usage notes |

Send a voice message, an audio file or a video and the bot replies with the
text. Supported audio formats: OGG, MP3, WAV, M4A, FLAC, AAC, WMA, OPUS, AMR,
AIFF. Supported video formats: MP4, MOV, M4V, WEBM, MKV, AVI, 3GP. A round
video note works too.

## How audio is handled

- **In hex mode**, every file is passed to Hex whole, whatever its format. Hex
  accepts WAV, AIFF, CAF, FLAC, MP3, Ogg (Vorbis and Opus), WebM/Matroska, and
  MP4/M4A/MOV including a video's soundtrack. It splits long files itself, so
  the chunking below applies to the `api` engine only.
- **Voice notes** (Ogg/Opus) and **WAV files** are split into one-minute parts
  with a two-second overlap. Each part is transcribed in turn and the message
  grows as the text arrives. No decoding and no ffmpeg: Ogg pages are copied
  into separate streams, WAV data is sliced.
- **MP3, M4A, FLAC and other formats** are sent to the server whole. The server
  decodes them. The trade-off: the text does not grow part by part, and a very
  long file can hit the request timeout.
- **Video files**, including round video notes, are also sent to the server
  whole. The bot does not pull the audio out of a video. Videos are never split
  into parts, so the transcription arrives once, at the end of the job, the
  same way the last part of a voice note does.
- A video works only if the Whisper server can read it. If the server refuses
  the file, the reply says so plainly.
- Files are queued. One file is transcribed at a time.

## The 20 MB limit

The Telegram Bot API will not hand a bot a file larger than 20 MB. Voice notes
of about 1.5 hours reach that, and MP3 files reach it much sooner.

For bigger files, run a local Bot API server (it raises the limit to 2 GB) and
point squeak at it:

```bash
TELEGRAM_API_URL=http://localhost:8081 ./squeak
```

You need `api_id` and `api_hash` from https://my.telegram.org to start that
server. See the [Bot API server guide](https://github.com/tdlib/telegram-bot-api).

## Build and test

```bash
go build ./...
go test ./...
go vet ./...
```

The test suite includes a smoke test that runs the whole flow against a fake
Telegram API and a fake Whisper server, so no token and no GPU are needed.

## Docker (optional)

Docker is not needed for normal use. If you prefer it:

```bash
docker build -t squeak .
docker run --rm --env-file .env -v "$PWD:/data" -e SETTINGS_FILE=/data/user_settings.json squeak
```

## License

MIT
