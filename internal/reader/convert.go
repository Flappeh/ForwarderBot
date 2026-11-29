package reader

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime"

	"github.com/flappeh/forwarderbot/internal/model"
	"github.com/go-telegram/bot/models"
	"github.com/gotd/td/tg"
)

// convertEntities maps MTProto entities to Bot API entities. Offsets are UTF-16 in both, so they copy as-is.
// CustomEmoji and MentionName are dropped (bots cannot send them; the fallback emoji stays in the text).
func convertEntities(in []tg.MessageEntityClass) []models.MessageEntity {
	out := make([]models.MessageEntity, 0, len(in))
	for _, e := range in {
		var me models.MessageEntity
		switch v := e.(type) {
		case *tg.MessageEntityBold:
			me = models.MessageEntity{Type: models.MessageEntityTypeBold, Offset: v.Offset, Length: v.Length}
		case *tg.MessageEntityItalic:
			me = models.MessageEntity{Type: models.MessageEntityTypeItalic, Offset: v.Offset, Length: v.Length}
		case *tg.MessageEntityUnderline:
			me = models.MessageEntity{Type: models.MessageEntityTypeUnderline, Offset: v.Offset, Length: v.Length}
		case *tg.MessageEntityStrike:
			me = models.MessageEntity{Type: models.MessageEntityTypeStrikethrough, Offset: v.Offset, Length: v.Length}
		case *tg.MessageEntitySpoiler:
			me = models.MessageEntity{Type: models.MessageEntityTypeSpoiler, Offset: v.Offset, Length: v.Length}
		case *tg.MessageEntityCode:
			me = models.MessageEntity{Type: models.MessageEntityTypeCode, Offset: v.Offset, Length: v.Length}
		case *tg.MessageEntityPre:
			me = models.MessageEntity{Type: models.MessageEntityTypePre, Offset: v.Offset, Length: v.Length, Language: v.Language}
		case *tg.MessageEntityTextURL:
			me = models.MessageEntity{Type: models.MessageEntityTypeTextLink, Offset: v.Offset, Length: v.Length, URL: v.URL}
		case *tg.MessageEntityBlockquote:
			t := models.MessageEntityTypeBlockquote
			if v.Collapsed {
				t = models.MessageEntityTypeExpandableBlockquote
			}
			me = models.MessageEntity{Type: t, Offset: v.Offset, Length: v.Length}
		case *tg.MessageEntityURL:
			me = models.MessageEntity{Type: models.MessageEntityTypeURL, Offset: v.Offset, Length: v.Length}
		case *tg.MessageEntityMention:
			me = models.MessageEntity{Type: models.MessageEntityTypeMention, Offset: v.Offset, Length: v.Length}
		case *tg.MessageEntityHashtag:
			me = models.MessageEntity{Type: models.MessageEntityTypeHashtag, Offset: v.Offset, Length: v.Length}
		case *tg.MessageEntityEmail:
			me = models.MessageEntity{Type: models.MessageEntityTypeEmail, Offset: v.Offset, Length: v.Length}
		case *tg.MessageEntityPhone:
			// Bot API name is "phone_number", not "phone".
			me = models.MessageEntity{Type: models.MessageEntityTypePhoneNumber, Offset: v.Offset, Length: v.Length}
		case *tg.MessageEntityCashtag:
			me = models.MessageEntity{Type: models.MessageEntityTypeCashtag, Offset: v.Offset, Length: v.Length}
		case *tg.MessageEntityBotCommand:
			me = models.MessageEntity{Type: models.MessageEntityTypeBotCommand, Offset: v.Offset, Length: v.Length}
		default:
			continue // CustomEmoji, MentionName, unknown
		}
		out = append(out, me)
	}
	return out
}

// classifyDocument maps a document to a media kind via its attributes, plus filename and dimensions.
func classifyDocument(d *tg.Document) (kind model.MediaKind, filename string, w, h, dur int) {
	var sticker, round, voice, animated, video, audio bool
	for _, a := range d.Attributes {
		switch v := a.(type) {
		case *tg.DocumentAttributeSticker:
			sticker = true
		case *tg.DocumentAttributeVideo:
			round = v.RoundMessage
			video = true
			w, h, dur = v.W, v.H, int(v.Duration)
		case *tg.DocumentAttributeAudio:
			voice = v.Voice
			audio = true
			dur = v.Duration
		case *tg.DocumentAttributeAnimated:
			animated = true
		case *tg.DocumentAttributeFilename:
			filename = v.FileName
		}
	}
	switch {
	case sticker:
		kind = model.KindSticker
	case video && round:
		kind = model.KindVideoNote
	case audio && voice:
		kind = model.KindVoice
	case animated:
		kind = model.KindAnimation
	case video:
		kind = model.KindVideo
	case audio:
		kind = model.KindAudio
	default:
		kind = model.KindDocument
	}
	if filename == "" {
		filename = "file"
		if exts, err := mime.ExtensionsByType(d.MimeType); err == nil && len(exts) > 0 {
			filename += exts[0]
		}
	}
	return kind, filename, w, h, dur
}

// largestPhotoSize returns the Type of the biggest downloadable size. Cached/stripped/path sizes are ignored.
func largestPhotoSize(p *tg.Photo) (thumbType string, ok bool) {
	if p == nil {
		return "", false
	}
	best := -1
	for _, s := range p.Sizes {
		switch v := s.(type) {
		case *tg.PhotoSize:
			if v.Size > best {
				best, thumbType, ok = v.Size, v.Type, true
			}
		case *tg.PhotoSizeProgressive:
			size := 0
			for _, n := range v.Sizes {
				size = max(size, n)
			}
			if size > best {
				best, thumbType, ok = size, v.Type, true
			}
		}
	}
	return thumbType, ok
}

// mediaPlaceholder returns the text sent in place of a media type we do not forward ("" for forwarded or unknown types).
func mediaPlaceholder(md tg.MessageMediaClass) string {
	switch v := md.(type) {
	case *tg.MessageMediaPoll:
		return "[poll]"
	case *tg.MessageMediaDice:
		return fmt.Sprintf("[dice %s %d]", v.Emoticon, v.Value)
	case *tg.MessageMediaGeo, *tg.MessageMediaGeoLive, *tg.MessageMediaVenue:
		return "[location]"
	case *tg.MessageMediaContact:
		return "[contact]"
	case *tg.MessageMediaWebPage:
		return "[link]"
	}
	return ""
}

// download fetches a whole file into memory, holding one of the Reader's download slots.
// size is a capacity hint (0 if unknown); the result is rejected if it exceeds model.MaxMediaBytes.
func (r *Reader) download(ctx context.Context, loc tg.InputFileLocationClass, size int64) ([]byte, error) {
	select {
	case r.dlSem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-r.dlSem }()

	var buf bytes.Buffer
	if size > 0 && size <= model.MaxMediaBytes {
		buf.Grow(int(size))
	}
	if _, err := r.client.Download(loc).Stream(ctx, &buf); err != nil {
		return nil, fmt.Errorf("download: %w", err)
	}
	if buf.Len() > model.MaxMediaBytes {
		return nil, errors.New("download: file exceeds media size limit")
	}
	return buf.Bytes(), nil
}

// buildPost turns one album or single message (msgs ascending by id) into a Post.
// Text and entities come from the first message with non-empty text; media from every message.
// Oversized documents are dropped and noted in Post.Skipped.
func (r *Reader) buildPost(ctx context.Context, srcID int64, msgs []*tg.Message) (*model.Post, error) {
	if len(msgs) == 0 {
		return nil, errors.New("buildPost: no messages")
	}
	p := &model.Post{SourceID: srcID}
	for _, m := range msgs {
		p.MsgID = max(p.MsgID, m.ID)
		if p.Text == "" && m.Message != "" {
			p.Text = m.Message
			p.Entities = convertEntities(m.Entities)
		}
	}

	placeholder := ""
	for _, m := range msgs {
		if ph := mediaPlaceholder(m.Media); ph != "" {
			placeholder = ph
		}
		switch md := m.Media.(type) {
		case *tg.MessageMediaPhoto:
			ph, ok := md.Photo.(*tg.Photo)
			if !ok {
				continue
			}
			thumb, ok := largestPhotoSize(ph)
			if !ok {
				continue
			}
			loc := &tg.InputPhotoFileLocation{ID: ph.ID, AccessHash: ph.AccessHash, FileReference: ph.FileReference, ThumbSize: thumb}
			data, err := r.download(ctx, loc, 0)
			if err != nil {
				return nil, fmt.Errorf("photo msg %d: %w", m.ID, err)
			}
			p.Media = append(p.Media, model.Media{Kind: model.KindPhoto, Filename: "photo.jpg", Data: data, Spoiler: md.Spoiler})

		case *tg.MessageMediaDocument:
			d, ok := md.Document.(*tg.Document)
			if !ok {
				continue
			}
			if d.Size > model.MaxMediaBytes {
				p.Skipped = "media too large (>50MB), skipped"
				continue
			}
			kind, name, w, h, dur := classifyDocument(d)
			loc := &tg.InputDocumentFileLocation{ID: d.ID, AccessHash: d.AccessHash, FileReference: d.FileReference}
			data, err := r.download(ctx, loc, d.Size)
			if err != nil {
				return nil, fmt.Errorf("document msg %d: %w", m.ID, err)
			}
			p.Media = append(p.Media, model.Media{Kind: kind, Filename: name, Data: data, Width: w, Height: h, Duration: dur, Spoiler: md.Spoiler})
		}
		// Other media (poll, geo, contact, web page) is not forwarded; it gets a placeholder only when there is nothing else to send.
	}
	if p.Text == "" && len(p.Media) == 0 {
		p.Text = placeholder
	}
	return p, nil
}
