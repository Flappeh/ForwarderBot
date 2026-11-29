package control

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/go-telegram/bot/models"

	"github.com/flappeh/forwarderbot/internal/model"
)

const pageSize = 8

// Screen is one bot message: plain text plus inline keyboard. Pure data, no I/O.
type Screen struct {
	Text   string
	Markup *models.InlineKeyboardMarkup
}

// arity is the number of int64 args per callback op. Callback data is "op[:arg...]".
var arity = map[string]int{
	"m": 0, "lg": 0,
	"s": 1, "ap": 1, "as": 1, "sd": 1, "xs": 1, "xsy": 1,
	"t": 1, "td": 1, "tx": 1, "txy": 1,
	"rt": 2, "rd": 2, "ka": 2, "kb": 2, "kp": 2, "kx": 2,
}

type action struct {
	op   string
	args []int64
}

func cbData(op string, args ...int64) string {
	parts := []string{op}
	for _, a := range args {
		parts = append(parts, strconv.FormatInt(a, 10))
	}
	return strings.Join(parts, ":")
}

func parseData(s string) (action, error) {
	parts := strings.Split(s, ":")
	n, ok := arity[parts[0]]
	if !ok || len(parts)-1 != n {
		return action{}, fmt.Errorf("bad callback data %q", s)
	}
	a := action{op: parts[0]}
	for _, p := range parts[1:] {
		v, err := strconv.ParseInt(p, 10, 64)
		if err != nil {
			return action{}, fmt.Errorf("bad callback data %q", s)
		}
		a.args = append(a.args, v)
	}
	return a, nil
}

// pageOf clamps page to the valid range for n items and returns the item bounds.
func pageOf(n, page int) (p, start, end, pages int) {
	pages = max((n+pageSize-1)/pageSize, 1)
	p = min(max(page, 0), pages-1)
	start = p * pageSize
	end = min(start+pageSize, n)
	return p, start, end, pages
}

func btn(text, cb string) models.InlineKeyboardButton {
	return models.InlineKeyboardButton{Text: text, CallbackData: cb}
}

func row(bs ...models.InlineKeyboardButton) []models.InlineKeyboardButton { return bs }

// kb builds a markup, dropping empty rows (e.g. a nav row with a single page).
func kb(rows ...[]models.InlineKeyboardButton) *models.InlineKeyboardMarkup {
	out := make([][]models.InlineKeyboardButton, 0, len(rows))
	for _, r := range rows {
		if len(r) > 0 {
			out = append(out, r)
		}
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: out}
}

func navRow(op string, p, pages int) []models.InlineKeyboardButton {
	var r []models.InlineKeyboardButton
	if p > 0 {
		r = append(r, btn("◀ Prev", cbData(op, int64(p-1))))
	}
	if p < pages-1 {
		r = append(r, btn("Next ▶", cbData(op, int64(p+1))))
	}
	return r
}

func name(title string, id int64) string {
	if title != "" {
		return clip(title, 40)
	}
	return strconv.FormatInt(id, 10)
}

// clip shortens s to n runes, appending an ellipsis when cut.
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func listOrNone(ws []string) string {
	if len(ws) == 0 {
		return "none"
	}
	return strings.Join(ws, ", ")
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func mainScreen(status string, loggedIn bool) Screen {
	rows := [][]models.InlineKeyboardButton{
		row(btn("📥 Sources", cbData("s", 0)), btn("📤 Targets", cbData("t", 0))),
	}
	if !loggedIn {
		rows = append(rows, row(btn("🔑 Login reader", cbData("lg"))))
	}
	rows = append(rows, row(btn("🔄 Refresh", cbData("m"))))
	return Screen{Text: "TeleForwardBot\nReader: " + status, Markup: kb(rows...)}
}

func sourcesScreen(srcs []model.Source, page int) Screen {
	p, start, end, pages := pageOf(len(srcs), page)
	var rows [][]models.InlineKeyboardButton
	for _, s := range srcs[start:end] {
		rows = append(rows, row(btn(name(s.Title, s.ID), cbData("sd", s.ID))))
	}
	rows = append(rows,
		navRow("s", p, pages),
		row(btn("➕ Add source", cbData("ap", 0))),
		row(btn("⬅ Back", cbData("m"))),
	)
	text := "Sources: none yet. Add one to start forwarding."
	if len(srcs) > 0 {
		text = fmt.Sprintf("Sources (%d)", len(srcs))
	}
	return Screen{Text: text, Markup: kb(rows...)}
}

// pickerScreen lists channels not yet added as sources (caller filters).
func pickerScreen(chs []model.Channel, page int) Screen {
	p, start, end, pages := pageOf(len(chs), page)
	var rows [][]models.InlineKeyboardButton
	for _, c := range chs[start:end] {
		rows = append(rows, row(btn(name(c.Title, c.ID), cbData("as", c.ID))))
	}
	rows = append(rows, navRow("ap", p, pages), row(btn("⬅ Back", cbData("s", 0))))
	text := "Pick a channel to add as source."
	if len(chs) == 0 {
		text = "No channels left to add."
	}
	return Screen{Text: text, Markup: kb(rows...)}
}

// sourceScreen shows one source with a toggle per target; routed marks targets that have a route.
func sourceScreen(s model.Source, tgts []model.Target, routed map[int64]bool) Screen {
	text := fmt.Sprintf("Source: %s\nID: %d\nTargets:", name(s.Title, s.ID), s.ID)
	var rows [][]models.InlineKeyboardButton
	if len(tgts) == 0 {
		text = "No targets yet. Add this bot as admin to a group/channel and it appears here."
	}
	for _, t := range tgts {
		mark := "⬜ "
		if routed[t.ID] {
			mark = "✅ "
		}
		rows = append(rows, row(btn(mark+name(t.Title, t.ID), cbData("rt", s.ID, t.ID))))
	}
	rows = append(rows,
		row(btn("🗑 Remove source", cbData("xs", s.ID))),
		row(btn("⬅ Back", cbData("s", 0))),
	)
	return Screen{Text: text, Markup: kb(rows...)}
}

func confirmScreen(text, yes, no string) Screen {
	return Screen{Text: text, Markup: kb(row(btn("✅ Yes", yes), btn("❌ No", no)))}
}

func routeScreen(r model.Route, srcName, tgtName string) Screen {
	pause := "⏸ Pause"
	if r.Paused {
		pause = "▶ Resume"
	}
	text := fmt.Sprintf("Route\nSource: %s\nTarget: %s\nAllow: %s\nBlock: %s\nPaused: %s",
		srcName, tgtName, listOrNone(r.Allow), listOrNone(r.Block), yesNo(r.Paused))
	return Screen{Text: text, Markup: kb(
		row(btn("✏️ Allow", cbData("ka", r.SourceID, r.TargetID)), btn("✏️ Block", cbData("kb", r.SourceID, r.TargetID))),
		row(btn(pause, cbData("kp", r.SourceID, r.TargetID))),
		row(btn("🗑 Remove route", cbData("kx", r.SourceID, r.TargetID))),
		row(btn("⬅ Back", cbData("sd", r.SourceID))),
	)}
}

// keywordPromptScreen asks for allow/block keywords; kind is "allow" or "block".
func keywordPromptScreen(kind string, src, tgt int64) Screen {
	return Screen{
		Text:   fmt.Sprintf("Send %s keywords separated by commas, or - to clear.", kind),
		Markup: kb(row(btn("⬅ Back", cbData("rd", src, tgt)))),
	}
}

func targetsScreen(tgts []model.Target, page int) Screen {
	p, start, end, pages := pageOf(len(tgts), page)
	var rows [][]models.InlineKeyboardButton
	for _, t := range tgts[start:end] {
		rows = append(rows, row(btn(name(t.Title, t.ID), cbData("td", t.ID))))
	}
	rows = append(rows, navRow("t", p, pages), row(btn("⬅ Back", cbData("m"))))
	text := "No targets yet. Add this bot as admin to a group/channel and it appears here."
	if len(tgts) > 0 {
		text = fmt.Sprintf("Targets (%d)", len(tgts))
	}
	return Screen{Text: text, Markup: kb(rows...)}
}

func targetScreen(t model.Target) Screen {
	return Screen{
		Text: fmt.Sprintf("Target: %s\nID: %d\nType: %s", name(t.Title, t.ID), t.ID, t.Type),
		Markup: kb(
			row(btn("🗑 Remove", cbData("tx", t.ID))),
			row(btn("⬅ Back", cbData("t", 0))),
		),
	}
}

// keypadScreen is the login code pad: digits so far, then a phone-pad layout.
func keypadScreen(digits string) Screen {
	key := func(label, k string) models.InlineKeyboardButton { return btn(label, keypadData(k)) }
	return Screen{
		Text: askPrompt("code") + "\nCode: " + spacedCode(digits),
		Markup: kb(
			row(key("1", "1"), key("2", "2"), key("3", "3")),
			row(key("4", "4"), key("5", "5"), key("6", "6")),
			row(key("7", "7"), key("8", "8"), key("9", "9")),
			row(key("⌫", kpBack), key("0", "0"), key("✅ Submit", kpOK)),
			row(key("❌ Cancel", kpCancel)),
		),
	}
}

// spacedCode renders "12" as "1 2 _ _ _": digits spaced, placeholders up to codeLen.
func spacedCode(digits string) string {
	cells := make([]string, max(len(digits), codeLen))
	for i := range cells {
		cells[i] = "_"
		if i < len(digits) {
			cells[i] = digits[i : i+1]
		}
	}
	return strings.Join(cells, " ")
}

func textScreen(text, back string) Screen {
	return Screen{Text: text, Markup: kb(row(btn("⬅ Back", back)))}
}
