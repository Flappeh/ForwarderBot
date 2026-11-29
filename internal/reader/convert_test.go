package reader

import (
	"reflect"
	"testing"

	"github.com/flappeh/forwarderbot/internal/model"
	"github.com/go-telegram/bot/models"
	"github.com/gotd/td/tg"
)

func TestConvertEntities(t *testing.T) {
	in := []tg.MessageEntityClass{
		&tg.MessageEntityBold{Offset: 0, Length: 1},
		&tg.MessageEntityTextURL{Offset: 2, Length: 3, URL: "https://x.y"},
		&tg.MessageEntityPre{Offset: 4, Length: 5, Language: "go"},
		&tg.MessageEntityBlockquote{Offset: 6, Length: 7},
		&tg.MessageEntityBlockquote{Offset: 8, Length: 9, Collapsed: true},
		&tg.MessageEntityPhone{Offset: 10, Length: 11},
		&tg.MessageEntityCustomEmoji{Offset: 12, Length: 2, DocumentID: 1},
		&tg.MessageEntityMentionName{Offset: 14, Length: 3, UserID: 1},
		&tg.MessageEntityMention{Offset: 17, Length: 4},
	}
	want := []models.MessageEntity{
		{Type: models.MessageEntityTypeBold, Offset: 0, Length: 1},
		{Type: models.MessageEntityTypeTextLink, Offset: 2, Length: 3, URL: "https://x.y"},
		{Type: models.MessageEntityTypePre, Offset: 4, Length: 5, Language: "go"},
		{Type: models.MessageEntityTypeBlockquote, Offset: 6, Length: 7},
		{Type: models.MessageEntityTypeExpandableBlockquote, Offset: 8, Length: 9},
		{Type: models.MessageEntityTypePhoneNumber, Offset: 10, Length: 11},
		{Type: models.MessageEntityTypeMention, Offset: 17, Length: 4},
	}
	if got := convertEntities(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("convertEntities:\n got %+v\nwant %+v", got, want)
	}
	if got := convertEntities(nil); len(got) != 0 {
		t.Fatalf("nil input: got %+v", got)
	}
}

func TestClassifyDocument(t *testing.T) {
	tests := []struct {
		name     string
		doc      *tg.Document
		kind     model.MediaKind
		filename string
		w, h     int
		dur      int
	}{
		{
			name:     "sticker",
			doc:      &tg.Document{MimeType: "image/webp", Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeSticker{}}},
			kind:     model.KindSticker,
			filename: "file.webp",
		},
		{
			name: "round video",
			doc: &tg.Document{MimeType: "video/mp4", Attributes: []tg.DocumentAttributeClass{
				&tg.DocumentAttributeVideo{RoundMessage: true, W: 240, H: 240, Duration: 7.9},
				&tg.DocumentAttributeFilename{FileName: "round.mp4"},
			}},
			kind: model.KindVideoNote, filename: "round.mp4", w: 240, h: 240, dur: 7,
		},
		{
			name: "voice",
			doc: &tg.Document{MimeType: "audio/ogg", Attributes: []tg.DocumentAttributeClass{
				&tg.DocumentAttributeAudio{Voice: true, Duration: 3},
			}},
			kind: model.KindVoice, filename: "file.oga", dur: 3,
		},
		{
			name: "audio file",
			doc: &tg.Document{MimeType: "audio/mpeg", Attributes: []tg.DocumentAttributeClass{
				&tg.DocumentAttributeAudio{Duration: 200},
				&tg.DocumentAttributeFilename{FileName: "song.mp3"},
			}},
			kind: model.KindAudio, filename: "song.mp3", dur: 200,
		},
		{
			name: "gif is animation, not video",
			doc: &tg.Document{MimeType: "video/mp4", Attributes: []tg.DocumentAttributeClass{
				&tg.DocumentAttributeAnimated{},
				&tg.DocumentAttributeVideo{W: 320, H: 200, Duration: 2},
				&tg.DocumentAttributeFilename{FileName: "anim.mp4"},
			}},
			kind: model.KindAnimation, filename: "anim.mp4", w: 320, h: 200, dur: 2,
		},
		{
			name: "plain video",
			doc: &tg.Document{MimeType: "video/mp4", Attributes: []tg.DocumentAttributeClass{
				&tg.DocumentAttributeVideo{W: 1280, H: 720, Duration: 61},
				&tg.DocumentAttributeFilename{FileName: "clip.mp4"},
			}},
			kind: model.KindVideo, filename: "clip.mp4", w: 1280, h: 720, dur: 61,
		},
		{
			name:     "unknown document without name or mime",
			doc:      &tg.Document{MimeType: "application/x-unknown-zzz"}, // no mime ext, so generic name
			kind:     model.KindDocument,
			filename: "file",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			kind, name, w, h, dur := classifyDocument(tc.doc)
			if kind != tc.kind || name != tc.filename || w != tc.w || h != tc.h || dur != tc.dur {
				t.Fatalf("got (%q, %q, %d, %d, %d), want (%q, %q, %d, %d, %d)",
					kind, name, w, h, dur, tc.kind, tc.filename, tc.w, tc.h, tc.dur)
			}
		})
	}
}

func TestLargestPhotoSize(t *testing.T) {
	p := &tg.Photo{Sizes: []tg.PhotoSizeClass{
		&tg.PhotoStrippedSize{Type: "i", Bytes: []byte{1}},
		&tg.PhotoSize{Type: "m", Size: 100},
		&tg.PhotoSizeProgressive{Type: "y", Sizes: []int{50, 900, 300}},
		&tg.PhotoSize{Type: "x", Size: 400},
	}}
	if typ, ok := largestPhotoSize(p); !ok || typ != "y" {
		t.Fatalf("got (%q, %v), want (\"y\", true)", typ, ok)
	}
	if _, ok := largestPhotoSize(&tg.Photo{}); ok {
		t.Fatal("empty photo: want ok=false")
	}
	if _, ok := largestPhotoSize(nil); ok {
		t.Fatal("nil photo: want ok=false")
	}
}

func TestCodeDigits(t *testing.T) {
	for in, want := range map[string]string{"1-2-3-4-5": "12345", " 98 76 ": "9876", "abc": ""} {
		if got := codeDigits(in); got != want {
			t.Errorf("codeDigits(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMediaPlaceholder(t *testing.T) {
	cases := []struct {
		name string
		md   tg.MessageMediaClass
		want string
	}{
		{"poll", &tg.MessageMediaPoll{}, "[poll]"},
		{"dice", &tg.MessageMediaDice{Emoticon: "🎲", Value: 4}, "[dice 🎲 4]"},
		{"geo", &tg.MessageMediaGeo{}, "[location]"},
		{"contact", &tg.MessageMediaContact{}, "[contact]"},
		{"webpage", &tg.MessageMediaWebPage{}, "[link]"},
		{"photo is forwarded", &tg.MessageMediaPhoto{}, ""},
		{"nil", nil, ""},
	}
	for _, tc := range cases {
		if got := mediaPlaceholder(tc.md); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
