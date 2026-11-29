// Package sender delivers model.Post values to Telegram chats via the Bot API.
package sender

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/flappeh/forwarderbot/internal/model"
)

var _ model.Sender = (*Sender)(nil)

const (
	maxAttempts = 5
	minGap      = 1100 * time.Millisecond // per-chat pacing between sends
)

type gate struct {
	mu   sync.Mutex
	last time.Time
}

// Sender implements model.Sender on top of a go-telegram/bot client.
type Sender struct {
	b   *bot.Bot
	st  model.Store
	log *slog.Logger

	mu    sync.Mutex
	gates map[int64]*gate
}

func New(b *bot.Bot, st model.Store, log *slog.Logger) *Sender {
	return &Sender{b: b, st: st, log: log, gates: map[int64]*gate{}}
}

// Deliver sends p to chatID and returns the chat id to use from now on (changes on migration to a supergroup).
func (s *Sender) Deliver(ctx context.Context, chatID int64, p *model.Post) (int64, error) {
	text := withNote(p.Text, p.Skipped)
	if len(p.Media) == 0 && text == "" {
		s.log.Warn("sender: nothing to send", "chat", chatID, "msg", p.MsgID, "why", "post has no text and no supported media")
		return chatID, nil
	}
	if err := s.post(ctx, &chatID, text, p); err != nil {
		return chatID, err
	}
	kinds := []string{}
	if text != "" {
		kinds = append(kinds, "text")
	}
	for _, m := range p.Media {
		kinds = append(kinds, string(m.Kind))
	}
	s.log.Info("sender: sent", "chat", chatID, "msg", p.MsgID, "kinds", kinds)
	return chatID, nil
}

// post sends text and media of p to *chatID, following chat migrations.
func (s *Sender) post(ctx context.Context, chatID *int64, text string, p *model.Post) error {
	if len(p.Media) == 0 {
		return s.send(ctx, chatID, func(c int64) error {
			return s.sendText(ctx, c, text, p.Entities)
		})
	}

	// Text rides as the caption of the first item when it fits; otherwise it goes as its own message.
	captionOK := captionFits(text, p.Media[0].Kind)
	for i, ch := range chunkAlbum(p.Media) {
		caption, ents := "", []models.MessageEntity(nil)
		if i == 0 && captionOK {
			caption, ents = text, p.Entities
		}
		err := s.send(ctx, chatID, func(c int64) error {
			if len(ch) == 1 {
				return s.sendSingle(ctx, c, ch[0], caption, ents)
			}
			return s.sendGroup(ctx, c, ch, caption, ents)
		})
		if err != nil {
			return err
		}
	}

	if text != "" && !captionOK {
		return s.send(ctx, chatID, func(c int64) error {
			return s.sendText(ctx, c, text, p.Entities)
		})
	}
	return nil
}

// Notify sends text to the owner (kv "owner_id"). Best effort: failures are logged only.
func (s *Sender) Notify(ctx context.Context, text string) {
	v, ok, err := s.st.GetKV(ctx, "owner_id")
	if err != nil {
		s.log.Warn("notify: read owner", "err", err)
		return
	}
	if !ok {
		return
	}
	owner, err := strconv.ParseInt(string(v), 10, 64)
	if err != nil {
		s.log.Warn("notify: bad owner_id", "err", err)
		return
	}
	chat := owner
	err = s.send(ctx, &chat, func(c int64) error {
		return s.sendText(ctx, c, text, nil)
	})
	if err != nil {
		s.log.Warn("notify: send", "err", err)
	}
}

func (s *Sender) sendText(ctx context.Context, chatID int64, text string, ents []models.MessageEntity) error {
	disabled := true
	_, err := s.b.SendMessage(ctx, &bot.SendMessageParams{
		ChatID:             chatID,
		Text:               text,
		Entities:           ents,
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: &disabled},
	})
	return err
}

func (s *Sender) sendSingle(ctx context.Context, chatID int64, m model.Media, caption string, ents []models.MessageEntity) error {
	// Built per call: the upload reader is consumed by each attempt.
	upload := func() models.InputFile {
		return &models.InputFileUpload{Filename: m.Filename, Data: bytes.NewReader(m.Data)}
	}
	var err error
	switch m.Kind {
	case model.KindPhoto:
		_, err = s.b.SendPhoto(ctx, &bot.SendPhotoParams{ChatID: chatID, Photo: upload(), Caption: caption, CaptionEntities: ents, HasSpoiler: m.Spoiler})
	case model.KindVideo:
		_, err = s.b.SendVideo(ctx, &bot.SendVideoParams{ChatID: chatID, Video: upload(), Width: m.Width, Height: m.Height, Duration: m.Duration, SupportsStreaming: true, HasSpoiler: m.Spoiler, Caption: caption, CaptionEntities: ents})
	case model.KindAudio:
		_, err = s.b.SendAudio(ctx, &bot.SendAudioParams{ChatID: chatID, Audio: upload(), Duration: m.Duration, Caption: caption, CaptionEntities: ents})
	case model.KindVoice:
		_, err = s.b.SendVoice(ctx, &bot.SendVoiceParams{ChatID: chatID, Voice: upload(), Duration: m.Duration, Caption: caption, CaptionEntities: ents})
	case model.KindAnimation:
		_, err = s.b.SendAnimation(ctx, &bot.SendAnimationParams{ChatID: chatID, Animation: upload(), Width: m.Width, Height: m.Height, Duration: m.Duration, HasSpoiler: m.Spoiler, Caption: caption, CaptionEntities: ents})
	case model.KindSticker:
		_, err = s.b.SendSticker(ctx, &bot.SendStickerParams{ChatID: chatID, Sticker: upload()})
	case model.KindVideoNote:
		_, err = s.b.SendVideoNote(ctx, &bot.SendVideoNoteParams{ChatID: chatID, VideoNote: upload(), Duration: m.Duration})
	default:
		_, err = s.b.SendDocument(ctx, &bot.SendDocumentParams{ChatID: chatID, Document: upload(), Caption: caption, CaptionEntities: ents})
	}
	return err
}

func (s *Sender) sendGroup(ctx context.Context, chatID int64, ch []model.Media, caption string, ents []models.MessageEntity) error {
	items := make([]models.InputMedia, 0, len(ch))
	for i, m := range ch {
		// Caption and entities go on the first item only. Readers are built per call (see sendSingle).
		att := bytes.NewReader(m.Data)
		ref := "attach://" + attachName(i, m.Filename)
		c, e := "", []models.MessageEntity(nil)
		if i == 0 {
			c, e = caption, ents
		}
		switch m.Kind {
		case model.KindPhoto:
			items = append(items, &models.InputMediaPhoto{Media: ref, MediaAttachment: att, Caption: c, CaptionEntities: e, HasSpoiler: m.Spoiler})
		case model.KindVideo:
			items = append(items, &models.InputMediaVideo{Media: ref, MediaAttachment: att, Caption: c, CaptionEntities: e, Width: m.Width, Height: m.Height, Duration: m.Duration, SupportsStreaming: true, HasSpoiler: m.Spoiler})
		case model.KindAudio:
			items = append(items, &models.InputMediaAudio{Media: ref, MediaAttachment: att, Caption: c, CaptionEntities: e, Duration: m.Duration})
		default:
			items = append(items, &models.InputMediaDocument{Media: ref, MediaAttachment: att, Caption: c, CaptionEntities: e})
		}
	}
	_, err := s.b.SendMediaGroup(ctx, &bot.SendMediaGroupParams{ChatID: chatID, Media: items})
	return err
}

// send runs fn against *chatID with pacing and retries. On chat migration it updates *chatID and retries.
func (s *Sender) send(ctx context.Context, chatID *int64, fn func(chat int64) error) error {
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err = s.pace(ctx, *chatID); err != nil {
			return err
		}
		if err = fn(*chatID); err == nil {
			return nil
		}
		var tm *bot.TooManyRequestsError
		var mg *bot.MigrateError
		switch {
		case errors.As(err, &tm):
			s.log.Warn("sender: rate limited", "chat", *chatID, "retry_after", tm.RetryAfter)
			if e := sleepCtx(ctx, time.Duration(tm.RetryAfter+1)*time.Second); e != nil {
				return e
			}
		case errors.As(err, &mg):
			s.log.Info("sender: chat migrated", "from", *chatID, "to", mg.MigrateToChatID)
			*chatID = int64(mg.MigrateToChatID)
		case isPermanent(err):
			return err
		default:
			s.log.Warn("sender: send failed, retrying", "chat", *chatID, "attempt", attempt, "err", err)
			if e := sleepCtx(ctx, time.Duration(attempt)*2*time.Second); e != nil {
				return e
			}
		}
	}
	return err
}

func isPermanent(err error) bool {
	return errors.Is(err, bot.ErrorForbidden) || errors.Is(err, bot.ErrorBadRequest) ||
		errors.Is(err, bot.ErrorUnauthorized) || errors.Is(err, bot.ErrorNotFound)
}

// pace waits until at least minGap has passed since the last send to chatID.
func (s *Sender) pace(ctx context.Context, chatID int64) error {
	s.mu.Lock()
	g := s.gates[chatID]
	if g == nil {
		g = &gate{}
		s.gates[chatID] = g
	}
	s.mu.Unlock()

	g.mu.Lock()
	defer g.mu.Unlock()
	if d := minGap - time.Since(g.last); d > 0 {
		if err := sleepCtx(ctx, d); err != nil {
			return err
		}
	}
	g.last = time.Now()
	return nil
}
