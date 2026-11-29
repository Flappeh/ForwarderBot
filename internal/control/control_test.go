package control

import (
	"math"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"

	"github.com/flappeh/forwarderbot/internal/model"
)

func allButtons(s Screen) []models.InlineKeyboardButton {
	var out []models.InlineKeyboardButton
	if s.Markup == nil {
		return nil
	}
	for _, r := range s.Markup.InlineKeyboard {
		out = append(out, r...)
	}
	return out
}

func hasData(s Screen, want string) bool {
	for _, b := range allButtons(s) {
		if b.CallbackData == want {
			return true
		}
	}
	return false
}

func TestParseDataRoundTrip(t *testing.T) {
	cases := []struct {
		op   string
		args []int64
	}{
		{"m", nil},
		{"lg", nil},
		{"s", []int64{3}},
		{"sd", []int64{-1001234567890}},
		{"rt", []int64{-100, -200}},
		{"kx", []int64{math.MinInt64, math.MaxInt64}},
	}
	for _, c := range cases {
		s := cbData(c.op, c.args...)
		a, err := parseData(s)
		if err != nil {
			t.Fatalf("parseData(%q): %v", s, err)
		}
		if a.op != c.op || len(a.args) != len(c.args) {
			t.Fatalf("parseData(%q) = %+v", s, a)
		}
		for i := range c.args {
			if a.args[i] != c.args[i] {
				t.Fatalf("parseData(%q) arg %d = %d, want %d", s, i, a.args[i], c.args[i])
			}
		}
	}
}

func TestParseDataRejects(t *testing.T) {
	for _, s := range []string{"", "zz", "rt:1", "rt:1:2:3", "m:1", "sd:abc", "sd:", "s:1.5"} {
		if _, err := parseData(s); err == nil {
			t.Errorf("parseData(%q): want error", s)
		}
	}
}

func TestCallbackDataFitsTelegramLimit(t *testing.T) {
	big := int64(math.MinInt64) // longest possible id, 20 chars
	src := model.Source{ID: big, Title: strings.Repeat("x", 200), LastMsgID: 1}
	tgt := model.Target{ID: big, Title: "t", Type: "supergroup"}
	route := model.Route{SourceID: big, TargetID: big}
	screens := map[string]Screen{
		"main":     mainScreen("logged in as someone", false),
		"sources":  sourcesScreen([]model.Source{src, src, src, src, src, src, src, src, src}, 1),
		"picker":   pickerScreen([]model.Channel{{ID: big, Title: "c"}}, 0),
		"source":   sourceScreen(src, []model.Target{tgt}, map[int64]bool{big: true}),
		"confirmX": confirmScreen("q", cbData("xsy", big), cbData("sd", big)),
		"confirmT": confirmScreen("q", cbData("txy", big), cbData("td", big)),
		"route":    routeScreen(route, "a", "b"),
		"keywords": keywordPromptScreen(kindAllow, big, big),
		"targets":  targetsScreen([]model.Target{tgt}, 0),
		"target":   targetScreen(tgt),
		"text":     textScreen("x", cbData("m")),
	}
	for name, s := range screens {
		for _, b := range allButtons(s) {
			if len(b.CallbackData) > 64 {
				t.Errorf("%s: callback %q is %d bytes", name, b.CallbackData, len(b.CallbackData))
			}
			if _, err := parseData(b.CallbackData); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
}

func TestPageOf(t *testing.T) {
	cases := []struct {
		n, page                              int
		wantP, wantStart, wantEnd, wantPages int
	}{
		{0, 5, 0, 0, 0, 1},
		{8, 0, 0, 0, 8, 1},
		{9, 0, 0, 0, 8, 2},
		{9, 1, 1, 8, 9, 2},
		{9, -3, 0, 0, 8, 2},
		{9, 99, 1, 8, 9, 2},
	}
	for _, c := range cases {
		p, s, e, pages := pageOf(c.n, c.page)
		if p != c.wantP || s != c.wantStart || e != c.wantEnd || pages != c.wantPages {
			t.Errorf("pageOf(%d,%d) = %d,%d,%d,%d want %d,%d,%d,%d",
				c.n, c.page, p, s, e, pages, c.wantP, c.wantStart, c.wantEnd, c.wantPages)
		}
	}
}

func TestSourcesScreenPaging(t *testing.T) {
	var srcs []model.Source
	for i := 1; i <= 9; i++ {
		srcs = append(srcs, model.Source{ID: int64(i), Title: "s"})
	}
	first := sourcesScreen(srcs, 0)
	if !hasData(first, cbData("s", 1)) || hasData(first, cbData("s", 0)) {
		t.Errorf("first page nav wrong: %+v", allButtons(first))
	}
	if n := countPrefix(first, "sd:"); n != 8 {
		t.Errorf("first page has %d source buttons, want 8", n)
	}
	last := sourcesScreen(srcs, 1)
	if !hasData(last, cbData("s", 0)) || hasData(last, cbData("s", 2)) {
		t.Errorf("last page nav wrong: %+v", allButtons(last))
	}
	if n := countPrefix(last, "sd:"); n != 1 {
		t.Errorf("last page has %d source buttons, want 1", n)
	}
}

func TestSourcesScreenEmpty(t *testing.T) {
	s := sourcesScreen(nil, 0)
	if !strings.Contains(s.Text, "none yet") {
		t.Errorf("empty text = %q", s.Text)
	}
	if !hasData(s, cbData("ap", 0)) || !hasData(s, cbData("m")) {
		t.Errorf("empty screen missing add/back")
	}
}

func TestMainScreenLoginButton(t *testing.T) {
	if !hasData(mainScreen("not logged in", false), cbData("lg")) {
		t.Error("login button missing when not logged in")
	}
	if hasData(mainScreen("logged in as x", true), cbData("lg")) {
		t.Error("login button shown while logged in")
	}
}

func TestSourceScreenToggles(t *testing.T) {
	src := model.Source{ID: 10, Title: "news"}
	tgts := []model.Target{{ID: -1, Title: "a"}, {ID: -2, Title: "b"}}
	s := sourceScreen(src, tgts, map[int64]bool{-2: true})
	var on, off int
	for _, b := range allButtons(s) {
		switch {
		case strings.HasPrefix(b.Text, "✅"):
			on++
		case strings.HasPrefix(b.Text, "⬜"):
			off++
		}
	}
	if on != 1 || off != 1 {
		t.Errorf("toggles on=%d off=%d, want 1/1", on, off)
	}
	if !hasData(s, cbData("rt", 10, -1)) {
		t.Error("toggle callback missing")
	}
	empty := sourceScreen(src, nil, nil)
	if !strings.Contains(empty.Text, "No targets yet") {
		t.Errorf("empty targets text = %q", empty.Text)
	}
}

func TestRouteScreenPauseLabel(t *testing.T) {
	r := model.Route{SourceID: 1, TargetID: 2, Allow: []string{"go"}}
	s := routeScreen(r, "src", "tgt")
	if !strings.Contains(s.Text, "Allow: go") || !strings.Contains(s.Text, "Block: none") {
		t.Errorf("route text = %q", s.Text)
	}
	if !hasLabel(s, "⏸ Pause") {
		t.Error("pause label missing for active route")
	}
	r.Paused = true
	if !hasLabel(routeScreen(r, "src", "tgt"), "▶ Resume") {
		t.Error("resume label missing for paused route")
	}
}

func TestParseKeywords(t *testing.T) {
	if got := parseKeywords(" - "); got != nil {
		t.Errorf("dash = %v, want nil", got)
	}
	got := parseKeywords("a, b ,, c")
	if len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Errorf("parseKeywords = %v", got)
	}
}

func TestClipIsRuneSafe(t *testing.T) {
	if got := clip("ééé", 2); got != "éé…" {
		t.Errorf("clip = %q", got)
	}
	if got := clip("ab", 5); got != "ab" {
		t.Errorf("clip short = %q", got)
	}
}

func TestPendingKeywordClearKeepsAsk(t *testing.T) {
	c := &Control{}
	ask := &pending{kind: kindAsk}
	c.setPending(ask)
	c.clearKeywordPending()
	if c.takePending() != ask {
		t.Fatal("ask pending was cleared by keyword clear")
	}
	c.setPending(&pending{kind: kindBlock})
	c.clearKeywordPending()
	if c.takePending() != nil {
		t.Fatal("keyword pending not cleared")
	}
}

func TestParseKeypad(t *testing.T) {
	for _, s := range []string{"kp:0", "kp:9", "kp:b", "kp:ok", "kp:x"} {
		if _, ok := parseKeypad(s); !ok {
			t.Errorf("parseKeypad(%q): want ok", s)
		}
	}
	for _, s := range []string{"kp:", "kp:10", "kp:z", "kp:1:2", "kp:-100:-200", "rt:1:2", "kp"} {
		if _, ok := parseKeypad(s); ok {
			t.Errorf("parseKeypad(%q): want not keypad", s)
		}
	}
}

func TestApplyKey(t *testing.T) {
	d := ""
	for _, k := range []string{"1", "2", kpBack, "3", kpOK} {
		d = applyKey(d, k)
	}
	if d != "13" {
		t.Errorf("digits = %q, want 13", d)
	}
	if got := applyKey("", kpBack); got != "" {
		t.Errorf("backspace on empty = %q", got)
	}
	full := strings.Repeat("9", maxCodeDigits)
	if got := applyKey(full, "1"); got != full {
		t.Errorf("digit past cap = %q", got)
	}
}

func TestSpacedCode(t *testing.T) {
	cases := map[string]string{
		"":       "_ _ _ _ _",
		"12":     "1 2 _ _ _",
		"123456": "1 2 3 4 5 6",
	}
	for in, want := range cases {
		if got := spacedCode(in); got != want {
			t.Errorf("spacedCode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestKeypadScreen(t *testing.T) {
	s := keypadScreen("12")
	if !strings.Contains(s.Text, "Code: 1 2 _ _ _") {
		t.Errorf("keypad text = %q", s.Text)
	}
	for _, want := range []string{keypadData("5"), keypadData(kpBack), keypadData(kpOK), keypadData(kpCancel)} {
		if !hasData(s, want) {
			t.Errorf("keypad missing %q", want)
		}
	}
	if n := countPrefix(s, "kp:"); n != 13 {
		t.Errorf("keypad has %d buttons, want 13", n)
	}
}

func TestKeypadCallbackDataFitsTelegramLimit(t *testing.T) {
	for _, b := range allButtons(keypadScreen("12345678")) {
		if len(b.CallbackData) > 64 {
			t.Errorf("callback %q is %d bytes", b.CallbackData, len(b.CallbackData))
		}
		if _, ok := parseKeypad(b.CallbackData); !ok {
			t.Errorf("callback %q does not parse as keypad", b.CallbackData)
		}
	}
}

func countPrefix(s Screen, prefix string) int {
	n := 0
	for _, b := range allButtons(s) {
		if strings.HasPrefix(b.CallbackData, prefix) {
			n++
		}
	}
	return n
}

func hasLabel(s Screen, label string) bool {
	for _, b := range allButtons(s) {
		if b.Text == label {
			return true
		}
	}
	return false
}
