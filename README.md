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
| `TELEGRAM_API_URL` | No | - | URL of a local Bot API server. Any URL you set is trusted, and it raises the file cap to 2 GiB |
| `MAX_FILE_SIZE` | No | 20 MB with the public API, 2 GiB with `TELEGRAM_API_URL` | Largest file to accept, in bytes. `20MB`, `1.5GiB` and `4096` all work |

There are no hidden choices. Startup checks every value and stops with exit
code 1 if one is missing or malformed. It reports every problem in one message,
so you do not fix them one restart at a time. Only three defaults remain, and
all three are harmless:

- `WHISPER_API_KEY` is `dummy`, because a local Whisper server ignores the
  token and the header needs some value.
- `SETTINGS_FILE` points into your config folder, because the file has to live
  somewhere. If the system has no config folder, startup stops and asks you to
  set `SETTINGS_FILE`; it never writes into the working directory.
- `MAX_FILE_SIZE` follows the API in use, because Telegram sets both limits.
  Set it to override them; a value that does not parse stops startup.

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
- A download goes to a temporary file in the system temp folder as it arrives,
  so a large file never sits in memory. The file is deleted when the job ends,
  whether it worked or not. Ogg and WAV files are then cut in memory; every
  other format is read from the temporary file while it uploads. The reply ends
  with the size of the file that was transcribed.

## File sizes and the local Bot API server

The public Bot API gives a bot no file larger than 20 MB. Voice notes of about
1.5 hours reach that, and MP3 files reach it much sooner. A local Bot API
server gives 2 GiB.

squeak picks the cap from the API in use:

| `TELEGRAM_API_URL` | Cap |
|---|---|
| not set (public API) | 20 MB |
| set (local server) | 2 GiB |

Any URL you set is trusted. squeak does not look at the string to guess whether
it is local; setting the value is the promise that a local server is there.
`MAX_FILE_SIZE` replaces the cap when you want another number.

The size is checked twice: against the size Telegram declares, before the
download starts, and against what actually arrives, for servers that do not
declare one. A file above the cap gets a short reply. On the public API that
reply names the local server as the way out. With `TELEGRAM_API_URL` set it
only gives the limit, because there is no other way out left.

### Run a local Bot API server

Use a prebuilt binary. You do not need Docker, and you do not need to compile.
squeak needs this server running beside it only for files over 20 MB; a
smaller file works with the public API alone.

1. Download the archive for Apple Silicon from the
   [v10.3 release](https://github.com/SwissCore92/telegram-bot-api-bin/releases/tag/v10.3),
   and the checksum file that sits next to it. On an Intel Mac, take
   `telegram-bot-api-v10.3-macos-amd64.tar.gz` instead.

   ```bash
   curl -LO https://github.com/SwissCore92/telegram-bot-api-bin/releases/download/v10.3/telegram-bot-api-v10.3-macos-arm64.tar.gz
   curl -LO https://github.com/SwissCore92/telegram-bot-api-bin/releases/download/v10.3/telegram-bot-api-v10.3-macos-arm64.tar.gz.sha256
   ```

2. Check the archive against the published sha256. It must print `OK`:

   ```bash
   shasum -a 256 -c telegram-bot-api-v10.3-macos-arm64.tar.gz.sha256
   ```

3. Unpack it, then remove the quarantine flag that macOS puts on downloads.
   The binary is ready to run as it is: it is arm64 and it is executable.

   ```bash
   tar -xzf telegram-bot-api-v10.3-macos-arm64.tar.gz
   xattr -d com.apple.quarantine telegram-bot-api-v10.3-macos-arm64/telegram-bot-api
   ./telegram-bot-api-v10.3-macos-arm64/telegram-bot-api --version   # Bot API 10.3
   ```

   If `xattr` says `No such xattr`, the flag is already gone and nothing is
   wrong.

4. Get `api_id` and `api_hash` from <https://my.telegram.org>, then start the
   server beside squeak. The flags are the same as for a compiled binary:

   ```bash
   mkdir -p "$HOME/.local/share/telegram-bot-api"

   ./telegram-bot-api-v10.3-macos-arm64/telegram-bot-api --local \
     --api-id=<your api id> \
     --api-hash=<your api hash> \
     --http-port=8081 \
     --dir="$HOME/.local/share/telegram-bot-api"
   ```

- `--local` lets the server hand files on this machine to a bot.
- `--http-port` is the port squeak talks to. 8081 is the usual choice.
- `--dir` is the folder the server uses for its own files. Give it several GB
  of disk: a 2 GiB video needs that room while it is processed.
- Then set `TELEGRAM_API_URL=http://127.0.0.1:8081` for squeak.

The server must be running while squeak runs; squeak does not start it. The
local server also makes the upload faster, because the file goes from Telegram
to the local server and from there to squeak over the loopback address, so it
does not cross the internet twice.

> **Footnote: compile from source.** To build it yourself instead, follow the
> [Bot API server guide](https://github.com/tdlib/telegram-bot-api). You need
> CMake, a C++ compiler and OpenSSL, and the build takes a while. The result is
> the same program, with the same flags.

## Build and test

```bash
go build ./...
go test ./...
go vet ./...
```

`TESTING.md` has a short manual checklist for a run on a real Mac.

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
