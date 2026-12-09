package bot

import (
	"context"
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
}

func newStream(api *tgbot.Bot, chatID int64, messageID int, now func() time.Time) *stream {
	return &stream{api: api, chatID: chatID, msgs: []int{messageID}, now: now}
}

// update shows everything transcribed so far.
func (s *stream) update(ctx context.Context, full string) {
	rest := full[s.consumed:]

	for units(rest) > messageLimit {
		part := firstChunk(rest, messageLimit)
		if part == "" {
			return
		}
		s.edit(ctx, s.msgs[len(s.msgs)-1], strings.TrimRight(part, " "))
		s.consumed += len(part)
		rest = full[s.consumed:]

		preview := firstChunk(rest, messageLimit-2)
		if preview == "" {
			return
		}
		id, ok := s.send(ctx, strings.TrimRight(preview, " ")+" ⏳")
		if !ok {
			return
		}
		s.msgs = append(s.msgs, id)
	}

	if strings.TrimSpace(rest) == "" {
		return
	}
	if s.now().Sub(s.lastEdit) < editInterval {
		return
	}
	s.lastEdit = s.now()
	s.edit(ctx, s.msgs[len(s.msgs)-1], withIndicator(rest))
}

// finish shows the last part without the running indicator.
func (s *stream) finish(ctx context.Context, full string) {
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

func (s *stream) edit(ctx context.Context, messageID int, text string) {
	_, err := s.api.EditMessageText(ctx, &tgbot.EditMessageTextParams{
		ChatID:    s.chatID,
		MessageID: messageID,
		Text:      text,
	})
	if err != nil && !strings.Contains(err.Error(), "not modified") {
		slog.Debug("edit transcription message", "error", err)
	}
}

func (s *stream) send(ctx context.Context, text string) (int, bool) {
	msg, err := s.api.SendMessage(ctx, &tgbot.SendMessageParams{ChatID: s.chatID, Text: text})
	if err != nil {
		slog.Warn("send overflow message", "error", err)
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
