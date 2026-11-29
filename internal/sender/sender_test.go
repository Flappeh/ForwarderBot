package sender

import (
	"strings"
	"testing"

	"github.com/flappeh/forwarderbot/internal/model"
)

func TestUTF16Len(t *testing.T) {
	cases := []struct {
		s    string
		want int
	}{
		{"", 0},
		{"abc", 3},
		{"é", 1},
		{"日本", 2},
		{"😀", 2},
		{"a😀", 3},
	}
	for _, c := range cases {
		if got := utf16Len(c.s); got != c.want {
			t.Errorf("utf16Len(%q) = %d, want %d", c.s, got, c.want)
		}
	}
}

func TestCaptionFits(t *testing.T) {
	cases := []struct {
		name string
		text string
		kind model.MediaKind
		want bool
	}{
		{"empty text", "", model.KindPhoto, false},
		{"ascii at limit", strings.Repeat("a", 1024), model.KindPhoto, true},
		{"ascii over limit", strings.Repeat("a", 1025), model.KindPhoto, false},
		{"emoji at limit (2 units each)", strings.Repeat("😀", 512), model.KindVideo, true},
		{"emoji over limit", strings.Repeat("😀", 513), model.KindVideo, false},
		{"sticker takes no caption", "hi", model.KindSticker, false},
		{"videonote takes no caption", "hi", model.KindVideoNote, false},
		{"voice takes caption", "hi", model.KindVoice, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := captionFits(c.text, c.kind); got != c.want {
				t.Errorf("captionFits = %v, want %v", got, c.want)
			}
		})
	}
}

func TestChunkAlbum(t *testing.T) {
	m := func(k model.MediaKind) model.Media { return model.Media{Kind: k} }
	media := []model.Media{
		m(model.KindPhoto), m(model.KindVideo), // visual, one chunk
		m(model.KindDocument), m(model.KindDocument), // document chunk, breaks on class change
		m(model.KindAnimation),                 // not groupable: singleton
		m(model.KindAudio), m(model.KindAudio), // audio chunk
	}
	got := chunkAlbum(media)
	want := []string{"photo,video", "document,document", "animation", "audio,audio"}
	if len(got) != len(want) {
		t.Fatalf("got %d chunks, want %d: %v", len(got), len(want), got)
	}
	for i, ch := range got {
		var kinds []string
		for _, x := range ch {
			kinds = append(kinds, string(x.Kind))
		}
		if strings.Join(kinds, ",") != want[i] {
			t.Errorf("chunk %d = %v, want %s", i, kinds, want[i])
		}
	}
}

func TestChunkAlbumLimitAndOrder(t *testing.T) {
	var media []model.Media
	for i := 0; i < 23; i++ {
		media = append(media, model.Media{Kind: model.KindPhoto, Filename: string(rune('a' + i))})
	}
	chunks := chunkAlbum(media)
	if len(chunks) != 3 || len(chunks[0]) != 10 || len(chunks[1]) != 10 || len(chunks[2]) != 3 {
		t.Fatalf("unexpected chunk sizes: %d chunks", len(chunks))
	}
	i := 0
	for _, ch := range chunks {
		for _, x := range ch {
			if x.Filename != string(rune('a'+i)) {
				t.Fatalf("order broken at %d: %q", i, x.Filename)
			}
			i++
		}
	}
}

func TestWithNote(t *testing.T) {
	if got := withNote("", ""); got != "" {
		t.Errorf("empty: %q", got)
	}
	if got := withNote("", "note"); got != "note" {
		t.Errorf("note only: %q", got)
	}
	if got := withNote("text", "note"); got != "text\nnote" {
		t.Errorf("text+note: %q", got)
	}
	if got := withNote("text", ""); got != "text" {
		t.Errorf("text only: %q", got)
	}
}

func TestAttachName(t *testing.T) {
	if got := attachName(3, "clip.mp4"); got != "m3.mp4" {
		t.Errorf("attachName = %q", got)
	}
	if got := attachName(0, "noext"); got != "m0" {
		t.Errorf("attachName no ext = %q", got)
	}
}
