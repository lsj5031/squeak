# Journal

One entry per decision, newest first. Every entry gives the date, the question,
the answer, the reason, and who decided.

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
