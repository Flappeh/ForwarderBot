package sender

import (
	"context"
	"path"
	"strconv"
	"time"

	"github.com/flappeh/forwarderbot/internal/model"
)

// captionLimit is Telegram's max caption length, counted in UTF-16 code units.
const captionLimit = 1024

// albumLimit is Telegram's max number of items in one sendMediaGroup call.
const albumLimit = 10

// utf16Len counts UTF-16 code units, the unit Telegram entity offsets use.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// captionable reports whether Telegram accepts a caption on this media kind.
func captionable(k model.MediaKind) bool {
	return k != model.KindSticker && k != model.KindVideoNote
}

// captionFits reports whether text can ride as the caption of a media item of kind k.
func captionFits(text string, k model.MediaKind) bool {
	return text != "" && captionable(k) && utf16Len(text) <= captionLimit
}

// albumClass groups kinds that Telegram allows in the same album. Empty means
// the kind cannot be in an album at all (animation, voice, sticker, videonote).
// Photo and video mix; document and audio only group with their own kind.
func albumClass(k model.MediaKind) string {
	switch k {
	case model.KindPhoto, model.KindVideo:
		return "visual"
	case model.KindDocument:
		return "document"
	case model.KindAudio:
		return "audio"
	}
	return ""
}

// chunkAlbum splits media, in order, into sendMediaGroup-sized pieces. Singleton
// chunks are sent as plain media. Order is preserved.
func chunkAlbum(media []model.Media) [][]model.Media {
	var out [][]model.Media
	var cur []model.Media
	curCls := ""
	flush := func() {
		if len(cur) > 0 {
			out = append(out, cur)
			cur, curCls = nil, ""
		}
	}
	for _, m := range media {
		cls := albumClass(m.Kind)
		if cls == "" {
			flush()
			out = append(out, []model.Media{m})
			continue
		}
		if len(cur) > 0 && (cls != curCls || len(cur) == albumLimit) {
			flush()
		}
		cur = append(cur, m)
		curCls = cls
	}
	flush()
	return out
}

// withNote appends the skipped-media note as a plain last line. Appending keeps
// existing entity offsets valid.
func withNote(text, note string) string {
	switch {
	case note == "":
		return text
	case text == "":
		return note
	}
	return text + "\n" + note
}

// attachName is the multipart part name for an album item. It keeps the file
// extension so Telegram can detect the type.
func attachName(i int, filename string) string {
	return "m" + strconv.Itoa(i) + path.Ext(filename)
}

// sleepCtx sleeps for d or until ctx is done.
func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
