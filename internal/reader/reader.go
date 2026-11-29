// Package reader is the MTProto user client that watches subscribed channels
// and feeds new posts to the sender.
package reader

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/telegram/query"
	"github.com/gotd/td/telegram/query/dialogs"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"github.com/flappeh/forwarderbot/internal/config"
	"github.com/flappeh/forwarderbot/internal/model"
	"github.com/flappeh/forwarderbot/internal/sessionfile"
)

var _ model.Reader = (*Reader)(nil)

const (
	albumWait    = 1500 * time.Millisecond
	historyBatch = 100
	channelsTTL  = 60 * time.Second
	seenCap      = 1000
	maxBackoff   = 60 * time.Second
	defaultPoll  = time.Minute
	maxDownloads = 2 // concurrent media downloads (used by download)

	watchdogEvery      = 5 * time.Minute // session probe interval (passed to watchdog)
	reloginNoticeEvery = 6 * time.Hour   // minimum gap between re-login notices
	reloginText        = "Reader session expired or was revoked. Open the bot menu and tap 'Login reader'."
)

var errNotLoggedIn = errors.New("reader: not logged in")

// reloginErrs are RPC errors that mean the user session cannot be used again without logging in.
var reloginErrs = []string{"AUTH_KEY_UNREGISTERED", "SESSION_REVOKED", "SESSION_EXPIRED", "USER_DEACTIVATED", "AUTH_KEY_DUPLICATED"}

// Reader implements model.Reader.
type Reader struct {
	cfg  config.Config
	st   model.Store
	snd  model.Sender
	pr   model.Prompter
	log  *slog.Logger
	sess telegram.SessionStorage

	// client is replaced on every connection attempt (gotd Client is single-use).
	cmu        sync.RWMutex
	client     *telegram.Client
	sessCancel context.CancelFunc // ends the current client.Run so Run reconnects
	live       *liveSession       // current session's update manager; nil when no session is up

	disp    tg.UpdateDispatcher
	dlSem   chan struct{}
	loginCh chan struct{}
	ctx     context.Context // Run's context, used by album flush timers

	status      atomic.Value // string
	loggedIn    atomic.Bool
	wasLoggedIn atomic.Bool // set once a login succeeds; a later logout means re-login is needed
	relogin     *notifyThrottle

	mu   sync.RWMutex // guards srcs
	srcs map[int64]*srcState

	chMu    sync.Mutex
	chCache []model.Channel
	chAt    time.Time

	albumMu sync.Mutex
	albums  map[albumKey]*album
}

// liveSession is one connected session: its update manager and the channels already tracked by it.
// tracked is guarded by Reader.cmu.
type liveSession struct {
	mgr     *updates.Manager
	api     *tg.Client
	tracked map[int64]bool
}

// srcState is one enabled source. Fields below mu are guarded by mu; run
// serializes processing so posts of one source go out in order.
type srcState struct {
	run sync.Mutex

	mu     sync.Mutex
	src    model.Source
	routes []model.Route
	floor  int
	seen   idSet
}

type srcSnap struct {
	src    model.Source
	routes []model.Route
	floor  int
}

type albumKey struct {
	src   int64
	group int64
}

type album struct {
	st    *srcState
	srcID int64
	msgs  []*tg.Message
	timer *time.Timer
}

// New builds a Reader. The MTProto session is kept in cfg.SessionFile.
func New(cfg config.Config, st model.Store, snd model.Sender, pr model.Prompter, log *slog.Logger) *Reader {
	r := &Reader{
		cfg:     cfg,
		st:      st,
		snd:     snd,
		pr:      pr,
		log:     log,
		sess:    sessionfile.New(cfg.SessionFile),
		dlSem:   make(chan struct{}, maxDownloads),
		loginCh: make(chan struct{}, 1),
		srcs:    map[int64]*srcState{},
		albums:  map[albumKey]*album{},
		ctx:     context.Background(),
		relogin: &notifyThrottle{now: time.Now, every: reloginNoticeEvery},
	}
	r.status.Store("connecting")
	r.disp = tg.NewUpdateDispatcher()
	r.disp.OnNewChannelMessage(r.onChannelMessage)
	return r
}

// Status returns "connecting" | "not logged in" | "logged in as <name>".
func (r *Reader) Status() string {
	s, _ := r.status.Load().(string)
	return s
}

// LoggedIn reports whether the user session is authorized.
func (r *Reader) LoggedIn() bool { return r.loggedIn.Load() }

// RequestLogin wakes the login waiter. No-op if already logged in or a request is pending.
func (r *Reader) RequestLogin() {
	if r.LoggedIn() {
		return
	}
	select {
	case r.loginCh <- struct{}{}:
	default:
	}
}

// Run connects and keeps the reader running until ctx is done. Failures
// reconnect with backoff (1s doubling to 60s, reset after a session that got ready).
func (r *Reader) Run(ctx context.Context) error {
	r.ctx = ctx
	if err := r.Reload(ctx); err != nil {
		r.log.Error("reader: initial reload", "err", err)
	}
	go r.watchdog(ctx, watchdogEvery)
	backoff := time.Second
	for {
		up, err := r.session(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if up {
			backoff = time.Second
		}
		r.loggedIn.Store(false)
		r.status.Store("connecting")
		r.log.Error("reader: session ended, reconnecting", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

// session runs one gotd client connection. up is true once updates were started.
func (r *Reader) session(ctx context.Context) (up bool, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v\n%s", p, debug.Stack())
		}
	}()

	defer func() {
		r.cmu.Lock()
		r.live = nil
		r.cmu.Unlock()
	}()

	mgr := updates.New(updates.Config{Handler: r.disp})
	client := telegram.NewClient(r.cfg.APIID, r.cfg.APIHash, telegram.Options{
		SessionStorage: r.sess,
		UpdateHandler:  mgr,
	})
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r.cmu.Lock()
	r.client, r.sessCancel = client, cancel
	r.cmu.Unlock()
	r.status.Store("connecting")

	err = client.Run(sctx, func(ctx context.Context) error {
		user, err := r.authorize(ctx, client)
		if err != nil {
			return err
		}
		name := user.FirstName
		if user.LastName != "" {
			name += " " + user.LastName
		}
		if name == "" {
			name = user.Username
		}
		r.status.Store("logged in as " + name)
		r.loggedIn.Store(true)
		r.wasLoggedIn.Store(true)
		r.relogin.reset()
		up = true

		api := client.API()
		live := &liveSession{mgr: mgr, api: api, tracked: map[int64]bool{}}
		r.cmu.Lock()
		r.live = live
		r.cmu.Unlock()
		return mgr.Run(ctx, api, user.ID, updates.AuthOptions{
			OnStart: func(ctx context.Context) {
				go r.trackChannels(ctx, live)
				go r.poll(ctx, api)
			},
		})
	})
	return up, err
}

// authorize waits until the session is authorized, running the login flow
// each time RequestLogin is called.
func (r *Reader) authorize(ctx context.Context, client *telegram.Client) (*tg.User, error) {
	flow := auth.NewFlow(newAuthenticator(r.pr), auth.SendCodeOptions{})
	for {
		st, err := client.Auth().Status(ctx)
		if err != nil {
			return nil, err
		}
		if st.Authorized && st.User != nil {
			return st.User, nil
		}
		r.status.Store("not logged in")
		if r.wasLoggedIn.Load() {
			r.notifyRelogin(ctx)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-r.loginCh:
		}
		if err := client.Auth().IfNecessary(ctx, flow); err != nil {
			r.log.Error("reader: login failed", "err", err)
			r.notify(ctx, "Reader login failed: "+err.Error())
		}
	}
}

// watchdog probes a connected session every `every` until ctx is done.
func (r *Reader) watchdog(ctx context.Context, every time.Duration) {
	defer r.recoverLog("watchdog")
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		r.probe(ctx)
	}
}

// probe checks the current session. If it needs a new login, the session is
// marked logged out, the user is notified, and the client run is ended so Run
// reconnects and waits for RequestLogin.
func (r *Reader) probe(ctx context.Context) {
	r.cmu.RLock()
	c, cancel := r.client, r.sessCancel
	r.cmu.RUnlock()
	if c == nil || cancel == nil || !r.LoggedIn() {
		return
	}
	st, err := c.Auth().Status(ctx)
	if err != nil {
		r.log.Warn("reader: session probe", "err", err)
	}
	if !needsRelogin(err, err == nil && st.Authorized) {
		return
	}
	r.loggedIn.Store(false)
	r.status.Store("not logged in")
	r.notifyRelogin(ctx)
	cancel()
}

// notifyRelogin sends the re-login notice unless one was sent within reloginNoticeEvery.
func (r *Reader) notifyRelogin(ctx context.Context) {
	if r.relogin.allow() {
		r.notify(ctx, reloginText)
	}
}

// poll runs catch-up now and then every PollEvery until ctx is done.
func (r *Reader) poll(ctx context.Context, api *tg.Client) {
	defer r.recoverLog("poll")
	every := r.cfg.PollEvery
	if every <= 0 {
		every = defaultPoll
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		r.catchUpAll(ctx, api)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (r *Reader) catchUpAll(ctx context.Context, api *tg.Client) {
	r.mu.RLock()
	states := make([]*srcState, 0, len(r.srcs))
	for _, st := range r.srcs {
		states = append(states, st)
	}
	r.mu.RUnlock()
	for _, st := range states {
		if ctx.Err() != nil {
			return
		}
		if err := r.catchUp(ctx, api, st); err != nil {
			r.log.Error("reader: catch-up", "source", st.snapshot().src.Title, "err", err)
		}
	}
}

// catchUp fetches history above the source floor and ingests it.
func (r *Reader) catchUp(ctx context.Context, api *tg.Client, st *srcState) error {
	snap := st.snapshot()
	active := anyActive(snap.routes)
	floor := snap.floor
	for {
		var raw []tg.MessageClass
		err := r.flood(ctx, func() error {
			res, err := api.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{
				Peer:      &tg.InputPeerChannel{ChannelID: snap.src.ID, AccessHash: snap.src.AccessHash},
				OffsetID:  floor,
				AddOffset: -historyBatch,
				Limit:     historyBatch,
			})
			if err != nil {
				return err
			}
			raw = nil
			if mm, ok := res.(tg.ModifiedMessagesMessages); ok {
				raw = mm.GetMessages()
			}
			return nil
		})
		if err != nil {
			return err
		}
		msgs := messagesAbove(raw, floor)
		if len(msgs) > 0 {
			r.log.Info("reader: catch-up", "source", snap.src.Title, "new", len(msgs), "floor", floor)
		}
		if active {
			for _, m := range msgs {
				r.ingest(ctx, snap.src.ID, m)
			}
		} else {
			r.skip(ctx, st, msgs)
		}
		if len(raw) < historyBatch {
			return nil
		}
		next := maxID(msgs)
		if next <= floor {
			return nil
		}
		floor = next
	}
}

// flood runs fn, sleeping through FLOOD_WAIT errors.
func (r *Reader) flood(ctx context.Context, fn func() error) error {
	for {
		err := fn()
		d, ok := telegram.AsFloodWait(err)
		if !ok {
			return err
		}
		r.log.Warn("reader: flood wait", "for", d)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d + time.Second):
		}
	}
}

func (r *Reader) onChannelMessage(ctx context.Context, _ tg.Entities, u *tg.UpdateNewChannelMessage) error {
	defer r.recoverLog("channel message")
	m, ok := u.Message.(*tg.Message)
	if !ok {
		r.log.Info("reader: update ignored", "type", fmt.Sprintf("%T", u.Message))
		return nil
	}
	p, ok := m.PeerID.(*tg.PeerChannel)
	if !ok {
		return nil
	}
	r.log.Info("reader: update", "channel", p.ChannelID, "msg", m.ID, "grouped", m.GroupedID, "source_known", r.source(p.ChannelID) != nil)
	r.ingest(ctx, p.ChannelID, m)
	return nil
}

// recoverLog must be deferred directly; it swallows and logs a panic.
func (r *Reader) recoverLog(what string) {
	if p := recover(); p != nil {
		r.log.Error("reader: panic", "what", what, "panic", p, "stack", string(debug.Stack()))
	}
}

// ingest routes one message: albums are buffered, everything else is processed now.
func (r *Reader) ingest(ctx context.Context, srcID int64, m *tg.Message) {
	defer r.recoverLog("ingest")
	st := r.source(srcID)
	if st == nil {
		return
	}
	fresh, active := st.route(m.ID)
	if !fresh {
		return
	}
	if !active {
		// No route to deliver to: still advance the floor so a route enabled later does not replay this post.
		r.skip(ctx, st, []*tg.Message{m})
		return
	}
	if m.GroupedID != 0 {
		r.bufferAlbum(st, srcID, m)
		return
	}
	r.process(ctx, st, []*tg.Message{m})
}

func (r *Reader) source(id int64) *srcState {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.srcs[id]
}

func (r *Reader) bufferAlbum(st *srcState, srcID int64, m *tg.Message) {
	key := albumKey{src: srcID, group: m.GroupedID}
	r.albumMu.Lock()
	defer r.albumMu.Unlock()
	a := r.albums[key]
	if a == nil {
		a = &album{st: st, srcID: srcID}
		r.albums[key] = a
		a.timer = time.AfterFunc(albumWait, func() { r.flushAlbum(key, a) })
	} else {
		a.timer.Reset(albumWait)
	}
	a.msgs = addUniqueMsg(a.msgs, m)
}

func (r *Reader) flushAlbum(key albumKey, a *album) {
	defer r.recoverLog("album flush")
	r.albumMu.Lock()
	if r.albums[key] != a {
		r.albumMu.Unlock()
		return
	}
	delete(r.albums, key)
	msgs := a.msgs
	r.albumMu.Unlock()
	sort.Slice(msgs, func(i, j int) bool { return msgs[i].ID < msgs[j].ID })
	r.process(r.ctx, a.st, msgs)
}

// process builds one post from msgs and delivers it to every matching route.
func (r *Reader) process(ctx context.Context, st *srcState, msgs []*tg.Message) {
	st.run.Lock()
	defer st.run.Unlock()
	defer r.recoverLog("process")

	st.mu.Lock()
	fresh := make([]*tg.Message, 0, len(msgs))
	for _, m := range msgs {
		if !isSkipped(st.floor, &st.seen, m.ID) {
			fresh = append(fresh, m)
		}
	}
	src, all := st.src, st.routes
	st.mu.Unlock()
	if len(fresh) == 0 {
		return
	}

	post, err := r.buildPost(ctx, src.ID, fresh)
	if err != nil {
		r.log.Error("reader: build post", "source", src.Title, "err", err)
		r.notify(ctx, fmt.Sprintf("Skipped post from %s: %v", src.Title, err))
		for _, rt := range all {
			outcome := fmt.Sprintf("error(%v)", err)
			if rt.Paused {
				outcome = "paused"
			}
			r.logRoute(src, rt, outcome)
		}
	} else {
		r.log.Info("reader: post", "source", src.Title, "msg_ids", msgIDs(fresh), "text_len", len(post.Text),
			"media", mediaKinds(post.Media), "skipped", post.Skipped, "active_routes", len(activeRoutes(all)))
		for _, rt := range all {
			if reason := routeSkip(rt, post.Text); reason != "" {
				r.logRoute(src, rt, reason)
			}
		}
		r.deliver(ctx, src, post, routesFor(all, post.Text))
	}
	r.commit(ctx, st, fresh)
}

// logRoute logs the outcome of one route for a post.
func (r *Reader) logRoute(src model.Source, rt model.Route, outcome string) {
	r.log.Info("reader: route result", "source", src.Title, "target", rt.TargetID, "outcome", outcome)
}

// deliver fans post out to the given routes concurrently and waits for all.
func (r *Reader) deliver(ctx context.Context, src model.Source, post *model.Post, routes []model.Route) {
	empty := post.Text == "" && post.Skipped == "" && len(post.Media) == 0
	var (
		wg       sync.WaitGroup
		migrated atomic.Bool
	)
	for _, rt := range routes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer r.recoverLog("deliver")
			newID, err := r.snd.Deliver(ctx, rt.TargetID, post)
			if err != nil {
				r.log.Error("reader: deliver", "source", src.Title, "target", rt.TargetID, "err", err)
				r.notify(ctx, fmt.Sprintf("Delivery failed %s -> %d: %v", src.Title, rt.TargetID, err))
				r.logRoute(src, rt, fmt.Sprintf("error(%v)", err))
				return
			}
			if empty {
				r.logRoute(src, rt, "empty (nothing to send)")
			} else {
				r.logRoute(src, rt, "delivered")
			}
			if newID != rt.TargetID {
				if err := r.st.MigrateTarget(ctx, rt.TargetID, newID); err != nil {
					r.log.Error("reader: migrate target", "err", err)
				}
				migrated.Store(true)
			}
		}()
	}
	wg.Wait()
	if migrated.Load() {
		if err := r.Reload(ctx); err != nil {
			r.log.Error("reader: reload after migration", "err", err)
		}
	}
}

// skip marks msgs processed without delivering them (the source has no active routes).
func (r *Reader) skip(ctx context.Context, st *srcState, msgs []*tg.Message) {
	if len(msgs) == 0 {
		return
	}
	st.run.Lock()
	defer st.run.Unlock()
	r.log.Info("reader: post skipped", "source", st.snapshot().src.Title, "msg_ids", msgIDs(msgs), "reason", "no active routes")
	r.commit(ctx, st, msgs)
}

// commit marks msgs processed and persists the new floor.
func (r *Reader) commit(ctx context.Context, st *srcState, msgs []*tg.Message) {
	st.mu.Lock()
	st.floor = markProcessed(st.floor, &st.seen, msgs)
	srcID, floor := st.src.ID, st.floor
	st.mu.Unlock()
	if err := r.st.SetLastMsgID(ctx, srcID, floor); err != nil {
		r.log.Error("reader: set last msg id", "err", err)
	}
}

func (r *Reader) notify(ctx context.Context, text string) {
	r.snd.Notify(ctx, text)
}

// Reload rebuilds the source and route cache from the store. Known sources keep their floor.
func (r *Reader) Reload(ctx context.Context) error {
	srcs, err := r.st.ListSources(ctx)
	if err != nil {
		return err
	}
	routes, err := r.st.ListRoutes(ctx)
	if err != nil {
		return err
	}
	byID := map[int64][]model.Route{}
	for _, rt := range routes {
		byID[rt.SourceID] = append(byID[rt.SourceID], rt)
	}

	r.mu.Lock()
	next := make(map[int64]*srcState, len(srcs))
	for _, s := range srcs {
		st := r.srcs[s.ID]
		if st == nil {
			st = &srcState{floor: s.LastMsgID}
		}
		st.mu.Lock()
		st.src = s
		st.routes = byID[s.ID]
		st.mu.Unlock()
		next[s.ID] = st
	}
	r.srcs = next
	r.mu.Unlock()

	r.cmu.RLock()
	live := r.live
	r.cmu.RUnlock()
	if live != nil {
		r.trackChannels(ctx, live)
	}
	return nil
}

// trackChannels asks the session's update manager to track every source channel it does not track yet.
// Without this the manager drops live updates from channels it has no stored state for.
func (r *Reader) trackChannels(ctx context.Context, live *liveSession) {
	defer r.recoverLog("track channels")
	r.mu.RLock()
	srcs := make([]model.Source, 0, len(r.srcs))
	for _, st := range r.srcs {
		srcs = append(srcs, st.snapshot().src)
	}
	r.mu.RUnlock()
	for _, s := range srcs {
		if ctx.Err() != nil {
			return
		}
		r.cmu.RLock()
		done := live.tracked[s.ID]
		r.cmu.RUnlock()
		if done {
			continue
		}
		var full *tg.MessagesChatFull
		err := r.flood(ctx, func() error {
			var err error
			full, err = live.api.ChannelsGetFullChannel(ctx, &tg.InputChannel{ChannelID: s.ID, AccessHash: s.AccessHash})
			return err
		})
		if err != nil {
			r.log.Warn("reader: track channel", "source", s.Title, "err", err)
			continue
		}
		pts, ok := channelPts(full)
		if !ok {
			r.log.Warn("reader: track channel", "source", s.Title, "err", "no channel pts")
			continue
		}
		if err := live.mgr.TrackChannel(ctx, s.ID, s.AccessHash, pts); err != nil {
			r.log.Warn("reader: track channel", "source", s.Title, "err", err)
			continue
		}
		r.cmu.Lock()
		live.tracked[s.ID] = true
		r.cmu.Unlock()
		r.log.Info("reader: tracking channel", "id", s.ID, "title", s.Title, "pts", pts)
	}
}

// ListChannels returns subscribed channels and supergroups, cached for 60s.
func (r *Reader) ListChannels(ctx context.Context) ([]model.Channel, error) {
	r.chMu.Lock()
	defer r.chMu.Unlock()
	if r.chCache != nil && time.Since(r.chAt) < channelsTTL {
		return append([]model.Channel(nil), r.chCache...), nil
	}
	api, err := r.api()
	if err != nil {
		return nil, err
	}
	out := []model.Channel{}
	err = r.flood(ctx, func() error {
		out = out[:0]
		return query.GetDialogs(api).BatchSize(100).ForEach(ctx, func(_ context.Context, e dialogs.Elem) error {
			p, ok := e.Peer.(*tg.InputPeerChannel)
			if !ok {
				return nil
			}
			ch, ok := e.Entities.Channel(p.ChannelID)
			if !ok || ch.Left || (!ch.Broadcast && !ch.Megagroup) {
				return nil
			}
			out = append(out, model.Channel{ID: p.ChannelID, AccessHash: p.AccessHash, Title: ch.Title, Broadcast: ch.Broadcast})
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	r.chCache, r.chAt = out, time.Now()
	return append([]model.Channel(nil), out...), nil
}

// AddSource stores c as a source starting at its current top message, then reloads.
func (r *Reader) AddSource(ctx context.Context, c model.Channel) error {
	api, err := r.api()
	if err != nil {
		return err
	}
	var top int
	err = r.flood(ctx, func() error {
		res, err := api.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{
			Peer:  &tg.InputPeerChannel{ChannelID: c.ID, AccessHash: c.AccessHash},
			Limit: 1,
		})
		if err != nil {
			return err
		}
		if mm, ok := res.(tg.ModifiedMessagesMessages); ok {
			top = maxIDOf(mm.GetMessages())
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("top message of %s: %w", c.Title, err)
	}
	if err := r.st.UpsertSource(ctx, model.Source{ID: c.ID, AccessHash: c.AccessHash, Title: c.Title, LastMsgID: top}); err != nil {
		return err
	}
	r.chMu.Lock()
	r.chCache = nil
	r.chMu.Unlock()
	return r.Reload(ctx)
}

func (r *Reader) api() (*tg.Client, error) {
	r.cmu.RLock()
	c := r.client
	r.cmu.RUnlock()
	if c == nil || !r.LoggedIn() {
		return nil, errNotLoggedIn
	}
	return c.API(), nil
}

// snapshot copies the mutable source fields under lock.
func (s *srcState) snapshot() srcSnap {
	s.mu.Lock()
	defer s.mu.Unlock()
	return srcSnap{src: s.src, routes: s.routes, floor: s.floor}
}

// route reports whether msg id is new for this source, and whether any route is active.
func (s *srcState) route(id int) (fresh, active bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !isSkipped(s.floor, &s.seen, id), anyActive(s.routes)
}

// ---- pure helpers ----

// channelPts returns the pts of a channel from its full-channel reply.
func channelPts(full *tg.MessagesChatFull) (int, bool) {
	if full == nil {
		return 0, false
	}
	cf, ok := full.FullChat.(*tg.ChannelFull)
	if !ok {
		return 0, false
	}
	return cf.Pts, true
}

// needsRelogin reports whether a session probe shows the user must log in again.
// Transient errors (network, flood wait) are not re-login.
func needsRelogin(err error, authorized bool) bool {
	if err != nil {
		return tgerr.Is(err, reloginErrs...)
	}
	return !authorized
}

// notifyThrottle lets one event through per every, timed by now.
type notifyThrottle struct {
	mu    sync.Mutex
	now   func() time.Time
	every time.Duration
	last  time.Time // zero until the first allow
}

// allow reports whether an event may fire now, and records it if so.
func (t *notifyThrottle) allow() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	if !t.last.IsZero() && now.Sub(t.last) < t.every {
		return false
	}
	t.last = now
	return true
}

// reset lets the next allow pass immediately.
func (t *notifyThrottle) reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.last = time.Time{}
}

// isSkipped: an id at or below floor, or already seen, is not processed again.
func isSkipped(floor int, seen *idSet, id int) bool {
	return id <= floor || seen.has(id)
}

// markProcessed records msgs as seen and returns the floor advanced past them. It never lowers floor.
func markProcessed(floor int, seen *idSet, msgs []*tg.Message) int {
	for _, m := range msgs {
		seen.add(m.ID)
		floor = nextFloor(floor, m.ID)
	}
	return floor
}

// nextFloor advances the floor to id if higher.
func nextFloor(floor, id int) int {
	if id > floor {
		return id
	}
	return floor
}

// addUniqueMsg appends m unless a message with the same id is already in msgs.
func addUniqueMsg(msgs []*tg.Message, m *tg.Message) []*tg.Message {
	for _, x := range msgs {
		if x.ID == m.ID {
			return msgs
		}
	}
	return append(msgs, m)
}

// activeRoutes keeps unpaused routes.
func activeRoutes(rs []model.Route) []model.Route {
	var out []model.Route
	for _, rt := range rs {
		if !rt.Paused {
			out = append(out, rt)
		}
	}
	return out
}

func anyActive(rs []model.Route) bool {
	for _, rt := range rs {
		if !rt.Paused {
			return true
		}
	}
	return false
}

// routeSkip returns why rt gets no delivery of text: "paused", "filtered(allow)" or
// "filtered(block)". It returns "" when the route delivers.
func routeSkip(rt model.Route, text string) string {
	switch {
	case rt.Paused:
		return "paused"
	case len(rt.Allow) > 0 && !model.MatchAny(rt.Allow, text):
		return "filtered(allow)"
	case model.MatchAny(rt.Block, text):
		return "filtered(block)"
	}
	return ""
}

// routesFor returns the unpaused routes whose Allow/Block keywords accept text.
func routesFor(rs []model.Route, text string) []model.Route {
	var out []model.Route
	for _, rt := range rs {
		if routeSkip(rt, text) == "" {
			out = append(out, rt)
		}
	}
	return out
}

// msgIDs lists message ids for logs.
func msgIDs(msgs []*tg.Message) []int {
	out := make([]int, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, m.ID)
	}
	return out
}

// mediaKinds lists the kind of each media item for logs.
func mediaKinds(ms []model.Media) []model.MediaKind {
	out := make([]model.MediaKind, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.Kind)
	}
	return out
}

// messagesAbove returns *tg.Message entries with id > floor, sorted ascending.
func messagesAbove(raw []tg.MessageClass, floor int) []*tg.Message {
	var out []*tg.Message
	for _, mc := range raw {
		if m, ok := mc.(*tg.Message); ok && m.ID > floor {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func maxID(msgs []*tg.Message) int {
	top := 0
	for _, m := range msgs {
		top = nextFloor(top, m.ID)
	}
	return top
}

func maxIDOf(raw []tg.MessageClass) int {
	top := 0
	for _, mc := range raw {
		top = nextFloor(top, mc.GetID())
	}
	return top
}

// idSet is a small insertion-ordered set capped at seenCap; the zero value is ready.
type idSet struct {
	m     map[int]struct{}
	order []int
}

func (s *idSet) has(id int) bool {
	_, ok := s.m[id]
	return ok
}

func (s *idSet) add(id int) {
	if s.has(id) {
		return
	}
	if s.m == nil {
		s.m = map[int]struct{}{}
	}
	s.m[id] = struct{}{}
	s.order = append(s.order, id)
	if len(s.order) > seenCap {
		delete(s.m, s.order[0])
		s.order = s.order[1:]
	}
}
