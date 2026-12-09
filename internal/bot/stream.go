package bot

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	tgbot "github.com/go-telegram/bot"
)

// stream edits the reply while chunks come back, and rolls the text into a new
// message when the current one is full.
type stream struct {
	api      *tgbot.Bot
	chatID   int64
	msgs     []int
	consumed int
	lastEdit time.Time
	now      func() time.Time
	sleep    func(time.Duration)
}

func newStream(api *tgbot.Bot, chatID int64, messageID int, now func() time.Time, sleep func(time.Duration)) *stream {
	if now == nil {
		now = time.Now
	}
	if sleep == nil {
		sleep = time.Sleep
	}
	return &stream{api: api, chatID: chatID, msgs: []int{messageID}, now: now, sleep: sleep}
}

// update shows everything transcribed so far.
func (s *stream) update(ctx context.Context, full string) {
	rest := s.rollover(ctx, full)

	if strings.TrimSpace(rest) == "" {
		return
	}
	if s.now().Sub(s.lastEdit) < editInterval {
		return
	}
	s.lastEdit = s.now()
	s.edit(ctx, s.msgs[len(s.msgs)-1], withIndicator(rest))
}

// rollover fills the current message and adds a new one when the text is too
// long. It returns the part that still fits in the last message.
func (s *stream) rollover(ctx context.Context, full string) string {
	rest := full[s.consumed:]

	for units(rest) > messageLimit {
		part := firstChunk(rest, messageLimit)
		if part == "" {
			return rest
		}
		s.edit(ctx, s.msgs[len(s.msgs)-1], strings.TrimRight(part, " "))
		s.consumed += len(part)
		rest = full[s.consumed:]

		preview := firstChunk(rest, messageLimit-2)
		if preview == "" {
			return rest
		}
		id, ok := s.send(ctx, strings.TrimRight(preview, " ")+" ⏳")
		if !ok {
			return rest
		}
		s.msgs = append(s.msgs, id)
	}

	return rest
}

// finish shows the last part without the running indicator. It fills earlier
// messages first, so one call is enough when nothing streamed.
func (s *stream) finish(ctx context.Context, full string) {
	s.rollover(ctx, full)
	rest := strings.TrimSpace(full[s.consumed:])
	if rest == "" {
		if s.consumed == 0 {
			s.edit(ctx, s.msgs[0], "No speech detected.")
			return
		}
		if len(s.msgs) > 1 {
			// The text filled the earlier messages exactly.
			s.delete(ctx, s.msgs[len(s.msgs)-1])
		}
		return
	}
	s.edit(ctx, s.msgs[len(s.msgs)-1], rest)
}

func withIndicator(text string) string {
	if units(text) > messageLimit-2 {
		return text
	}
	return text + " ⏳"
}

// edit replaces the text of the message. When the edit cannot work, the text
// goes into one new message and later edits use that message, so text is
// never lost and no edit loops.
func (s *stream) edit(ctx context.Context, messageID int, text string) {
	if s.tryEdit(ctx, messageID, text) {
		return
	}

	id, ok := s.send(ctx, text)
	if !ok {
		return
	}
	if n := len(s.msgs); n > 0 && s.msgs[n-1] == messageID {
		s.msgs[n-1] = id
	}
}

// tryEdit edits once, and once more after a short wait when Telegram asks for
// it. A "message is not modified" answer counts as success.
func (s *stream) tryEdit(ctx context.Context, messageID int, text string) bool {
	err := s.editOnce(ctx, messageID, text)
	if err == nil {
		return true
	}

	var limited *tgbot.TooManyRequestsError
	if errors.As(err, &limited) {
		wait := time.Duration(limited.RetryAfter) * time.Second
		if wait <= 0 {
			wait = time.Second
		}
		if wait <= maxRateLimitWait {
			sleepContext(ctx, s.sleep, wait)
			if retryErr := s.editOnce(ctx, messageID, text); retryErr == nil {
				return true
			}
		}
	}

	slog.Debug("edit transcription message", "error", err)
	return false
}

func (s *stream) editOnce(ctx context.Context, messageID int, text string) error {
	_, err := s.api.EditMessageText(ctx, &tgbot.EditMessageTextParams{
		ChatID:    s.chatID,
		MessageID: messageID,
		Text:      text,
	})
	if err != nil && strings.Contains(err.Error(), "not modified") {
		return nil
	}
	return err
}

// sleepContext waits, but stops early when the job is cancelled.
func sleepContext(ctx context.Context, sleep func(time.Duration), wait time.Duration) {
	if ctx.Err() != nil {
		return
	}
	done := make(chan struct{})
	go func() {
		sleep(wait)
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (s *stream) send(ctx context.Context, text string) (int, bool) {
	msg, err := s.api.SendMessage(ctx, &tgbot.SendMessageParams{ChatID: s.chatID, Text: text})
	if err != nil {
		slog.Warn("send transcription message", "error", err)
		return 0, false
	}
	return msg.ID, true
}

func (s *stream) delete(ctx context.Context, messageID int) {
	_, err := s.api.DeleteMessage(ctx, &tgbot.DeleteMessageParams{ChatID: s.chatID, MessageID: messageID})
	if err != nil {
		slog.Debug("delete empty message", "error", err)
	}
}
