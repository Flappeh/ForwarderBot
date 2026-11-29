// Package control is the owner-facing inline-keyboard UI of the control bot.
package control

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/flappeh/forwarderbot/internal/model"
)

const ownerKey = "owner_id"

var _ model.Prompter = (*Control)(nil)

// Control runs the owner UI. Handlers run concurrently, so shared state sits behind mu.
type Control struct {
	b        *bot.Bot
	st       model.Store
	password string
	log      *slog.Logger

	mu   sync.Mutex // guards rd and pend
	rd   model.Reader
	pend *pending
}

func New(b *bot.Bot, st model.Store, password string, log *slog.Logger) *Control {
	return &Control{b: b, st: st, password: password, log: log}
}

// SetReader wires the reader; main builds control before the reader exists.
func (c *Control) SetReader(rd model.Reader) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rd = rd
}

// Register installs the single dispatcher that sees every update.
func (c *Control) Register() {
	c.b.RegisterHandlerMatchFunc(func(*models.Update) bool { return true }, c.dispatch)
}

func (c *Control) dispatch(ctx context.Context, _ *bot.Bot, u *models.Update) {
	defer func() {
		if r := recover(); r != nil {
			c.log.Error("control panic", "panic", r)
		}
	}()
	switch {
	case u.CallbackQuery != nil:
		c.onCallback(ctx, u.CallbackQuery)
	case u.MyChatMember != nil:
		c.onMyChatMember(ctx, u.MyChatMember)
	case u.Message != nil:
		c.onMessage(ctx, u.Message)
	}
}

func (c *Control) reader() model.Reader {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rd
}

func (c *Control) needReader() (model.Reader, error) {
	rd := c.reader()
	if rd == nil {
		return nil, errors.New("reader not ready")
	}
	return rd, nil
}

func (c *Control) reload(ctx context.Context) error {
	if rd := c.reader(); rd != nil {
		return rd.Reload(ctx)
	}
	return nil
}

func (c *Control) readerState() (string, bool) {
	rd := c.reader()
	if rd == nil {
		return "reader not ready", false
	}
	return rd.Status(), rd.LoggedIn()
}

// ownerID returns the owner's user id, 0 if none is claimed yet.
func (c *Control) ownerID(ctx context.Context) (int64, error) {
	v, ok, err := c.st.GetKV(ctx, ownerKey)
	if err != nil || !ok {
		return 0, err
	}
	return strconv.ParseInt(string(v), 10, 64)
}

func (c *Control) say(ctx context.Context, chat int64, text string) {
	if _, err := c.b.SendMessage(ctx, &bot.SendMessageParams{ChatID: chat, Text: text}); err != nil {
		c.log.Warn("control send failed", "err", err)
	}
}

func (c *Control) deleteMsg(ctx context.Context, m *models.Message) {
	if _, err := c.b.DeleteMessage(ctx, &bot.DeleteMessageParams{ChatID: m.Chat.ID, MessageID: m.ID}); err != nil {
		c.log.Debug("control delete failed", "err", err)
	}
}

// ref addresses the message a screen lives in. msg 0 means "send a new one".
type ref struct {
	chat int64
	msg  int
}

func refOf(cq *models.CallbackQuery) ref {
	if m := cq.Message.Message; m != nil {
		return ref{chat: m.Chat.ID, msg: m.ID}
	}
	return ref{chat: cq.From.ID}
}

// show edits the referenced message, or sends a new one. Returns the message id.
func (c *Control) show(ctx context.Context, r ref, s Screen) (int, error) {
	if r.msg == 0 {
		m, err := c.b.SendMessage(ctx, &bot.SendMessageParams{ChatID: r.chat, Text: s.Text, ReplyMarkup: s.Markup})
		if err != nil {
			return 0, err
		}
		return m.ID, nil
	}
	_, err := c.b.EditMessageText(ctx, &bot.EditMessageTextParams{ChatID: r.chat, MessageID: r.msg, Text: s.Text, ReplyMarkup: s.Markup})
	if err != nil && strings.Contains(err.Error(), "message is not modified") {
		return r.msg, nil
	}
	return r.msg, err
}

// claim handles "/login <password>" in private chat. Works from anyone with the password.
func (c *Control) claim(ctx context.Context, m *models.Message, pw string) {
	c.deleteMsg(ctx, m) // never leave the password in the chat
	if c.password == "" || subtle.ConstantTimeCompare([]byte(pw), []byte(c.password)) != 1 {
		c.say(ctx, m.Chat.ID, "wrong password")
		return
	}
	if err := c.st.SetKV(ctx, ownerKey, []byte(strconv.FormatInt(m.From.ID, 10))); err != nil {
		c.say(ctx, m.Chat.ID, "could not save owner: "+err.Error())
		return
	}
	status, loggedIn := c.readerState()
	s := mainScreen(status, loggedIn)
	s.Text = "ok\n\n" + s.Text
	if _, err := c.show(ctx, ref{chat: m.Chat.ID}, s); err != nil {
		c.log.Warn("control send failed", "err", err)
	}
}

func (c *Control) onMessage(ctx context.Context, m *models.Message) {
	if m.Chat.Type != models.ChatTypePrivate || m.From == nil || m.Text == "" {
		return
	}
	if pw, ok := strings.CutPrefix(m.Text, "/login "); ok {
		c.claim(ctx, m, strings.TrimSpace(pw))
		return
	}
	owner, err := c.ownerID(ctx)
	if err != nil {
		c.log.Warn("control owner lookup failed", "err", err)
		return
	}
	if owner == 0 || m.From.ID != owner {
		return
	}
	if strings.TrimSpace(m.Text) == "/start" {
		c.clearKeywordPending()
		status, loggedIn := c.readerState()
		if _, err := c.show(ctx, ref{chat: m.Chat.ID}, mainScreen(status, loggedIn)); err != nil {
			c.log.Warn("control send failed", "err", err)
		}
		return
	}
	if c.keypadOpen() {
		c.deleteMsg(ctx, m) // a typed code would be invalidated by Telegram, and must not stay in chat
		return
	}
	if p := c.takePending(); p != nil {
		c.answer(ctx, m, p)
	}
}

// answer consumes the owner's text for a pending input.
func (c *Control) answer(ctx context.Context, m *models.Message, p *pending) {
	c.deleteMsg(ctx, m) // keywords and codes are not kept in the chat
	text := strings.TrimSpace(m.Text)
	switch p.kind {
	case kindAsk:
		select {
		case p.ans <- text:
		default:
		}
	case kindAllow, kindBlock:
		if err := c.saveKeywords(ctx, p, text); err != nil {
			c.say(ctx, p.chat, err.Error())
			return
		}
		if err := c.showRoute(ctx, ref{chat: p.chat, msg: p.msg}, p.src, p.tgt); err != nil {
			c.say(ctx, p.chat, err.Error())
		}
	}
}

func (c *Control) saveKeywords(ctx context.Context, p *pending, text string) error {
	r, ok, err := c.st.GetRoute(ctx, p.src, p.tgt)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("route no longer exists")
	}
	if p.kind == kindAllow {
		r.Allow = parseKeywords(text)
	} else {
		r.Block = parseKeywords(text)
	}
	if err := c.st.UpsertRoute(ctx, r); err != nil {
		return err
	}
	return c.reload(ctx)
}

func (c *Control) onMyChatMember(ctx context.Context, u *models.ChatMemberUpdated) {
	owner, err := c.ownerID(ctx)
	if err != nil || owner == 0 || u.From.ID != owner || u.Chat.Type == models.ChatTypePrivate {
		return
	}
	wasIn := isMember(u.OldChatMember.Type)
	switch u.NewChatMember.Type {
	case models.ChatMemberTypeOwner, models.ChatMemberTypeAdministrator, models.ChatMemberTypeMember:
		if err := c.st.UpsertTarget(ctx, model.Target{ID: u.Chat.ID, Title: u.Chat.Title, Type: string(u.Chat.Type)}); err != nil {
			c.log.Warn("control upsert target failed", "err", err)
			return
		}
		if !wasIn {
			c.say(ctx, owner, "Added to "+u.Chat.Title)
		}
	case models.ChatMemberTypeLeft, models.ChatMemberTypeBanned:
		if err := c.st.DeleteTarget(ctx, u.Chat.ID); err != nil {
			c.log.Warn("control delete target failed", "err", err)
			return
		}
		if wasIn {
			c.say(ctx, owner, "Removed from "+u.Chat.Title)
		}
	}
}

func isMember(t models.ChatMemberType) bool {
	switch t {
	case models.ChatMemberTypeOwner, models.ChatMemberTypeAdministrator, models.ChatMemberTypeMember, models.ChatMemberTypeRestricted:
		return true
	}
	return false
}

func (c *Control) onCallback(ctx context.Context, cq *models.CallbackQuery) {
	err := c.route(ctx, cq)
	ans := &bot.AnswerCallbackQueryParams{CallbackQueryID: cq.ID}
	if err != nil {
		c.log.Warn("control action failed", "data", cq.Data, "err", err)
		ans.Text, ans.ShowAlert = clip(err.Error(), 190), true
	}
	if _, aerr := c.b.AnswerCallbackQuery(ctx, ans); aerr != nil {
		c.log.Warn("control answer callback failed", "err", aerr)
	}
}

// route runs one button press. Non-owner presses are ignored.
func (c *Control) route(ctx context.Context, cq *models.CallbackQuery) error {
	owner, err := c.ownerID(ctx)
	if err != nil {
		return err
	}
	if owner == 0 || cq.From.ID != owner {
		return nil
	}
	c.clearKeywordPending()
	r := refOf(cq)
	if key, ok := parseKeypad(cq.Data); ok {
		return c.keypadPress(ctx, r, key)
	}
	a, err := parseData(cq.Data)
	if err != nil {
		return err
	}
	arg := func(i int) int64 { return a.args[i] }
	switch a.op {
	case "m":
		status, loggedIn := c.readerState()
		_, err = c.show(ctx, r, mainScreen(status, loggedIn))
	case "lg":
		err = c.loginReader(ctx, r)
	case "s":
		err = c.showSources(ctx, r, int(arg(0)))
	case "ap":
		err = c.showPicker(ctx, r, int(arg(0)))
	case "as":
		err = c.addSource(ctx, r, arg(0))
	case "sd":
		err = c.showSource(ctx, r, arg(0))
	case "xs":
		_, err = c.show(ctx, r, confirmScreen(fmt.Sprintf("Remove source %d and all its routes?", arg(0)),
			cbData("xsy", arg(0)), cbData("sd", arg(0))))
	case "xsy":
		if err = c.st.DeleteSource(ctx, arg(0)); err == nil {
			err = c.reload(ctx)
		}
		if err == nil {
			err = c.showSources(ctx, r, 0)
		}
	case "rt":
		err = c.toggleRoute(ctx, r, arg(0), arg(1))
	case "rd":
		err = c.showRoute(ctx, r, arg(0), arg(1))
	case "ka", "kb":
		kind := kindAllow
		if a.op == "kb" {
			kind = kindBlock
		}
		err = c.askKeywords(ctx, r, kind, arg(0), arg(1))
	case "kp":
		err = c.togglePause(ctx, r, arg(0), arg(1))
	case "kx":
		if err = c.st.DeleteRoute(ctx, arg(0), arg(1)); err == nil {
			err = c.reload(ctx)
		}
		if err == nil {
			err = c.showSource(ctx, r, arg(0))
		}
	case "t":
		err = c.showTargets(ctx, r, int(arg(0)))
	case "td":
		err = c.showTarget(ctx, r, arg(0))
	case "tx":
		_, err = c.show(ctx, r, confirmScreen(fmt.Sprintf("Remove target %d and its routes? The bot stays in the chat.", arg(0)),
			cbData("txy", arg(0)), cbData("td", arg(0))))
	case "txy":
		if err = c.st.DeleteTarget(ctx, arg(0)); err == nil {
			err = c.reload(ctx)
		}
		if err == nil {
			err = c.showTargets(ctx, r, 0)
		}
	}
	return err
}

func (c *Control) loginReader(ctx context.Context, r ref) error {
	rd, err := c.needReader()
	if err != nil {
		return err
	}
	if !rd.LoggedIn() {
		rd.RequestLogin()
	}
	_, err = c.show(ctx, r, textScreen("Follow prompts in this chat.", cbData("m")))
	return err
}

func (c *Control) showSources(ctx context.Context, r ref, page int) error {
	srcs, err := c.st.ListSources(ctx)
	if err != nil {
		return err
	}
	_, err = c.show(ctx, r, sourcesScreen(srcs, page))
	return err
}

func (c *Control) showPicker(ctx context.Context, r ref, page int) error {
	rd, err := c.needReader()
	if err != nil {
		return err
	}
	chs, err := rd.ListChannels(ctx)
	if err != nil {
		return err
	}
	srcs, err := c.st.ListSources(ctx)
	if err != nil {
		return err
	}
	have := make(map[int64]bool, len(srcs))
	for _, s := range srcs {
		have[s.ID] = true
	}
	var free []model.Channel
	for _, ch := range chs {
		if !have[ch.ID] {
			free = append(free, ch)
		}
	}
	_, err = c.show(ctx, r, pickerScreen(free, page))
	return err
}

func (c *Control) addSource(ctx context.Context, r ref, id int64) error {
	rd, err := c.needReader()
	if err != nil {
		return err
	}
	chs, err := rd.ListChannels(ctx)
	if err != nil {
		return err
	}
	for _, ch := range chs {
		if ch.ID == id {
			if err := rd.AddSource(ctx, ch); err != nil {
				return err
			}
			return c.showSource(ctx, r, id)
		}
	}
	return errors.New("channel not found, reopen the picker")
}

func (c *Control) showSource(ctx context.Context, r ref, id int64) error {
	s, ok, err := c.st.GetSource(ctx, id)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("source not found")
	}
	tgts, err := c.st.ListTargets(ctx)
	if err != nil {
		return err
	}
	routes, err := c.st.RoutesForSource(ctx, id)
	if err != nil {
		return err
	}
	routed := make(map[int64]bool, len(routes))
	for _, rt := range routes {
		routed[rt.TargetID] = true
	}
	_, err = c.show(ctx, r, sourceScreen(s, tgts, routed))
	return err
}

func (c *Control) toggleRoute(ctx context.Context, r ref, src, tgt int64) error {
	_, ok, err := c.st.GetRoute(ctx, src, tgt)
	if err != nil {
		return err
	}
	if !ok {
		if err := c.st.UpsertRoute(ctx, model.Route{SourceID: src, TargetID: tgt}); err != nil {
			return err
		}
		if err := c.reload(ctx); err != nil {
			return err
		}
	}
	return c.showRoute(ctx, r, src, tgt)
}

func (c *Control) togglePause(ctx context.Context, r ref, src, tgt int64) error {
	rt, ok, err := c.st.GetRoute(ctx, src, tgt)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("route not found")
	}
	rt.Paused = !rt.Paused
	if err := c.st.UpsertRoute(ctx, rt); err != nil {
		return err
	}
	if err := c.reload(ctx); err != nil {
		return err
	}
	return c.showRoute(ctx, r, src, tgt)
}

func (c *Control) names(ctx context.Context, src, tgt int64) (string, string, error) {
	s, _, err := c.st.GetSource(ctx, src)
	if err != nil {
		return "", "", err
	}
	t, _, err := c.st.GetTarget(ctx, tgt)
	if err != nil {
		return "", "", err
	}
	return name(s.Title, src), name(t.Title, tgt), nil
}

func (c *Control) showRoute(ctx context.Context, r ref, src, tgt int64) error {
	rt, ok, err := c.st.GetRoute(ctx, src, tgt)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("route not found")
	}
	sn, tn, err := c.names(ctx, src, tgt)
	if err != nil {
		return err
	}
	_, err = c.show(ctx, r, routeScreen(rt, sn, tn))
	return err
}

func (c *Control) askKeywords(ctx context.Context, r ref, kind string, src, tgt int64) error {
	msg, err := c.show(ctx, r, keywordPromptScreen(kind, src, tgt))
	if err != nil {
		return err
	}
	c.setPending(&pending{kind: kind, src: src, tgt: tgt, chat: r.chat, msg: msg})
	return nil
}

func (c *Control) showTargets(ctx context.Context, r ref, page int) error {
	tgts, err := c.st.ListTargets(ctx)
	if err != nil {
		return err
	}
	_, err = c.show(ctx, r, targetsScreen(tgts, page))
	return err
}

func (c *Control) showTarget(ctx context.Context, r ref, id int64) error {
	t, ok, err := c.st.GetTarget(ctx, id)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("target not found")
	}
	_, err = c.show(ctx, r, targetScreen(t))
	return err
}
