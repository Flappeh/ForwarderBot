# TeleForwardBot (Go) — Design & Contracts

Module: `github.com/flappeh/forwarderbot`. Go 1.27. Deps already in go.mod: `github.com/gotd/td v0.166.1`, `github.com/go-telegram/bot v1.31.0`, `github.com/jackc/pgx/v5`. Logging: stdlib `log/slog` (JSON handler). No other deps without need.

Purpose: a user account (MTProto, gotd) reads posts from subscribed channels; a bot (Bot API, go-telegram/bot) re-sends the full content (text+entities, photos, video, docs, voice, stickers, albums) to chosen groups WITHOUT Telegram's forward feature. All control is via the bot's inline keyboards. Runs 24/7 in Docker Swarm, state in Postgres, single active instance.

## Packages & owners (each worker writes ONLY its own files)

| Pkg | Files | Contract |
|---|---|---|
| `internal/model` | `model.go` | shared types + interfaces (below, verbatim) |
| `internal/config` | `config.go` | env loader |
| `internal/store` | `store.go`, `migrate.go`, `session.go`, `lock.go` | Postgres |
| `internal/reader` | `reader.go`, `convert.go`, `auth.go` | gotd user client |
| `internal/sender` | `sender.go`, `entities_util.go` | Bot API delivery |
| `internal/control` | `control.go`, `screens.go`, `pending.go` | inline-keyboard UI |
| `internal/health` | `health.go` | /healthz + healthcheck cmd |
| `cmd/forwarder` | `main.go` | wiring |
| deploy | `Dockerfile`, `stack.yml`, `.env.example`, `.dockerignore`, `.gitignore`, `README.md` | |

## internal/model/model.go (verbatim)

```go
package model

import (
	"context"

	"github.com/go-telegram/bot/models"
)

type MediaKind string

const (
	KindPhoto     MediaKind = "photo"
	KindVideo     MediaKind = "video"
	KindDocument  MediaKind = "document"
	KindAudio     MediaKind = "audio"
	KindVoice     MediaKind = "voice"
	KindAnimation MediaKind = "animation" // GIF
	KindSticker   MediaKind = "sticker"
	KindVideoNote MediaKind = "videonote"
)

type Media struct {
	Kind     MediaKind
	Filename string
	Data     []byte // fully downloaded, <= MaxMediaBytes
	Width    int
	Height   int
	Duration int // seconds
	Spoiler  bool
}

const MaxMediaBytes = 50 << 20 // Bot API upload cap

// Post is one channel message, or one album (len(Media) > 1).
type Post struct {
	SourceID int64 // raw MTProto channel id (positive)
	MsgID    int   // highest message id in the post
	Text     string
	Entities []models.MessageEntity // already converted, UTF-16 offsets
	Media    []Media
	Skipped  string // non-empty if media was dropped (too big / unsupported); sender appends a note
}

type Source struct {
	ID         int64 // raw channel id
	AccessHash int64
	Title      string
	LastMsgID  int
}

// Target = chat the bot is a member of (group/supergroup/channel). ID is Bot API chat id (negative, e.g. -100123...).
type Target struct {
	ID    int64
	Title string
	Type  string // "group"|"supergroup"|"channel"
}

type Route struct {
	SourceID int64
	TargetID int64
	Allow    []string // if non-empty: post text must contain one (case-insensitive, word match)
	Block    []string // if any matches: drop
	Paused   bool
}

// Channel = subscribed channel discovered by the reader (not yet a Source).
type Channel struct {
	ID         int64
	AccessHash int64
	Title      string
	Broadcast  bool // false = megagroup
}

type Store interface {
	Ping(ctx context.Context) error
	GetKV(ctx context.Context, key string) (val []byte, found bool, err error)
	SetKV(ctx context.Context, key string, val []byte) error

	ListSources(ctx context.Context) ([]Source, error)
	GetSource(ctx context.Context, id int64) (Source, bool, error)
	UpsertSource(ctx context.Context, s Source) error
	SetLastMsgID(ctx context.Context, id int64, last int) error
	DeleteSource(ctx context.Context, id int64) error // cascades routes

	ListTargets(ctx context.Context) ([]Target, error)
	GetTarget(ctx context.Context, id int64) (Target, bool, error)
	UpsertTarget(ctx context.Context, t Target) error
	DeleteTarget(ctx context.Context, id int64) error // cascades routes
	MigrateTarget(ctx context.Context, oldID, newID int64) error // chat migrated to supergroup

	ListRoutes(ctx context.Context) ([]Route, error)
	RoutesForSource(ctx context.Context, sourceID int64) ([]Route, error)
	GetRoute(ctx context.Context, sourceID, targetID int64) (Route, bool, error)
	UpsertRoute(ctx context.Context, r Route) error
	DeleteRoute(ctx context.Context, sourceID, targetID int64) error
}

// Sender delivers a Post to one chat. Handles rate limit, retry, 429, chat migration.
// Returns the (possibly new) chat id after migration.
type Sender interface {
	Deliver(ctx context.Context, chatID int64, p *Post) (newChatID int64, err error)
	Notify(ctx context.Context, text string) // best-effort message to owner (failures, etc.)
}

// Reader = gotd user client.
type Reader interface {
	// Status: "connecting" | "not logged in" | "logged in as <name>"
	Status() string
	LoggedIn() bool
	// RequestLogin starts interactive login (phone/code/2FA) using Prompter. Non-blocking; no-op if already logged in or in progress.
	RequestLogin()
	// ListChannels lists subscribed channels/supergroups (errors if not logged in).
	ListChannels(ctx context.Context) ([]Channel, error)
	// AddSource stores channel as source with LastMsgID = current top message (no history replay) and reloads routing.
	AddSource(ctx context.Context, c Channel) error
	// Reload re-reads sources/routes from the store (call after any change).
	Reload(ctx context.Context) error
}

// Prompter asks the owner a question through the control bot and blocks for the reply.
// kind is "phone" | "code" | "password".
type Prompter interface {
	Ask(ctx context.Context, kind string) (string, error)
}

// Keyword matching shared by reader routing: whole-word, case-insensitive. Implemented in model/match.go.
// func MatchAny(keywords []string, text string) bool
```

Also create `internal/model/match.go` with `MatchAny` (regexp `(?i)(^|[^\p{L}\p{N}_])` + QuoteMeta(k) + `($|[^\p{L}\p{N}_])`) and a table-driven test.

## internal/config

`Load() (Config, error)`. For every var, if `NAME_FILE` is set read that file (trim) — Swarm secrets (`/run/secrets/...`).

```go
type Config struct {
	APIID       int    // API_ID (required)
	APIHash     string // API_HASH (required)
	BotToken    string // BOT_TOKEN (required)
	BotPassword string // BOT_PASSWORD (required) — owner claim via /login <pw>
	DatabaseURL string // DATABASE_URL (required, pgx URL)
	HealthAddr  string // HEALTH_ADDR default ":8080"
	PollEvery   time.Duration // CATCHUP_INTERVAL default 2m
}
```

## internal/store

`New(ctx, url string) (*Store, error)` returns `*Store` implementing `model.Store`; pgxpool; `Close()`; runs idempotent migrations in `migrate.go` (embedded SQL string, `CREATE TABLE IF NOT EXISTS`):

- `kv(key text pk, val bytea not null)`
- `sources(id bigint pk, access_hash bigint not null, title text not null, last_msg_id int not null default 0)`
- `targets(id bigint pk, title text not null, type text not null)`
- `routes(source_id bigint references sources on delete cascade, target_id bigint references targets on delete cascade, allow text[] not null default '{}', block text[] not null default '{}', paused bool not null default false, primary key(source_id,target_id))`

`MigrateTarget`: in one tx insert new target copy, move routes, delete old.

`session.go`: `func (s *Store) SessionStorage() session.Storage` (gotd `session.Storage`: `LoadSession(ctx) ([]byte, error)` returning `session.ErrNotFound` if absent; `StoreSession(ctx, data) error`), kv key `mtproto_session`.

`lock.go`: `func (s *Store) AcquireSingleton(ctx) (release func(), lost <-chan struct{}, err error)` — dedicated pool conn, blocking `pg_advisory_lock(727274)` (honor ctx); goroutine pings that conn every 10s, closes `lost` if it fails. Prevents two Swarm replicas sharing one MTProto session.

Table-driven test not required; one integration test guarded by env `TEST_DATABASE_URL` (skip if unset).

## internal/reader (gotd)

`New(cfg config.Config, st model.Store, snd model.Sender, pr model.Prompter, log *slog.Logger) *Reader` implements `model.Reader`; `Run(ctx) error` blocks until ctx done, never returns early on transient errors (loop with backoff 1s→60s; reset on success).

Facts verified from gotd v0.166.1 source:
- `telegram.NewClient(apiID, apiHash, telegram.Options{SessionStorage: st.SessionStorage(), UpdateHandler: gaps, ...})`; `client.Run(ctx, func(ctx) error)`.
- Updates: `d := tg.NewUpdateDispatcher()`; `gaps := updates.New(updates.Config{Handler: d})` (in-mem state). After auth: `gaps.Run(ctx, client.API(), self.ID, updates.AuthOptions{OnStart: ...})` (blocks). Register `d.OnNewChannelMessage(func(ctx context.Context, e tg.Entities, u *tg.UpdateNewChannelMessage) error)`; message is `u.Message.(*tg.Message)`, channel `msg.PeerID.(*tg.PeerChannel).ChannelID`. Ignore `*tg.MessageService`.
- `auth.NewFlow(authenticator, auth.SendCodeOptions{})` + `client.Auth().IfNecessary(ctx, flow)`; `client.Auth().Status(ctx)` → `*auth.Status{Authorized bool; User *tg.User}`. Authenticator must implement `auth.UserAuthenticator`: `Phone`, `Password`, `Code(ctx, *tg.AuthSentCode)`, `AcceptTermsOfService(ctx, tg.HelpTermsOfService) error` (return `&auth.SignUpRequired{TermsOfService: tos}`), `SignUp(ctx) (auth.UserInfo, error)` (return error). Phone/Password/Code call `Prompter.Ask(ctx,"phone"|"password"|"code")`. `auth.go` holds this. Code must be sanitized to digits only (user types `1-2-3-4-5` to avoid Telegram invalidating shared codes).
- If not authorized: Status = "not logged in"; wait for `RequestLogin()` signal (buffered chan 1) or ctx.Done; then run the Flow. On auth failure, log, notify owner via `snd.Notify`, back to waiting.
- Downloads: `client.Download(loc).Stream(ctx, &buf)` with `loc` = `*tg.InputPhotoFileLocation{ID,AccessHash,FileReference,ThumbSize}` (ThumbSize = `Type` of largest `*tg.PhotoSize`/`*tg.PhotoSizeProgressive`) or `*tg.InputDocumentFileLocation{ID,AccessHash,FileReference}`. Semaphore of 2 concurrent downloads. Document `Size > model.MaxMediaBytes` → skip, set `Post.Skipped`.
- Dialogs: `query.GetDialogs(api).BatchSize(100).Iter()` (`github.com/gotd/td/telegram/query`); `elem.Peer` is `*tg.InputPeerChannel` for channels; title from `elem.Entities.Channel(id)` (`*tg.Channel{Title, Broadcast, Megagroup}`).
- History: `api.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{Peer: &tg.InputPeerChannel{ChannelID, AccessHash}, OffsetID: floor, AddOffset: -100, Limit: 100})` returns messages with id > floor, newest first; result implements `tg.ModifiedMessagesMessages` (`GetMessages()`); sort ascending; loop while 100 returned.
- Wrap every RPC in a helper retrying on `telegram.AsFloodWait(err)` (sleep d + 1s, honor ctx).

Behavior:
1. Cache (RWMutex) of enabled sources: map[sourceID]*srcState{Source, floor int, mu sync.Mutex, seen map[int]struct{} bounded 1000} and routes per source. `Reload` rebuilds; keep `floor`/`seen` for already-known sources; new source floor = its LastMsgID.
2. Ingest(msg): skip if source unknown, no unpaused routes, `id <= floor` or in `seen`. If `msg.GroupedID != 0`, buffer in album map keyed (source, groupedID), flush 1.5s after the last arrival (time.AfterFunc reset) as one Post. Else process immediately.
3. Process: build Post (convert.go: text, entities, media download), then for each unpaused route of the source: apply `model.MatchAny` Allow/Block against Post.Text; call `snd.Deliver` (targets concurrently via errgroup-free WaitGroup, wait all). On Deliver error: log + `snd.Notify` (short, include source title + target title + error). If `newChatID != chatID` call `st.MigrateTarget` and `Reload`. After all done: mark seen, `st.SetLastMsgID(max id)`.
4. Catch-up: after login/connect and then every `cfg.PollEvery`, run history catch-up per source (floor-based as above) through Ingest. This covers downtime and any missed live updates.
5. Per-message `defer recover()` → log, continue. A panic must never kill the loop.
6. Entity conversion (convert.go) tg → `models.MessageEntity` (UTF-16 offsets identical): Bold→bold, Italic→italic, Underline→underline, Strike→strikethrough, Spoiler→spoiler, Code→code, Pre(Language)→pre, TextUrl→text_link(URL), Blockquote→blockquote (expandable_blockquote if `Collapsed`), URL/Mention/Hashtag/Email/Phone/Cashtag/BotCommand → keep same-name type (auto-detected, harmless), CustomEmoji → DROP (bots cannot send them; fallback emoji char stays in text), MentionName → drop. Unit-test the converter.
7. Media classification for `*tg.Document` via attributes: Sticker→sticker; Video with RoundMessage→videonote; Audio with Voice→voice; Animated→animation; Video→video; Audio→audio; else document. Filename from `DocumentAttributeFilename` else `file`+ext by mime. Photo → photo (filename `photo.jpg`). Other media (poll, geo, contact, web page) → text only; if no text, ignore.
8. `ListChannels` caches 60s. `AddSource(c)`: fetch top message id via GetHistory Limit 1, `UpsertSource{LastMsgID: top}`, `Reload`.
9. `Status()` thread-safe via atomic.

## internal/sender (Bot API)

`New(b *bot.Bot, st model.Store, log *slog.Logger) *Sender` implements `model.Sender`. `Notify` reads owner id from kv `owner_id` (decimal string); no-op if none.

Per-chat rate limiter: map[chatID]*gate, min 1.1s between sends (mutex + last time); groups additionally cap ~18/min is handled by 429 retry.

`Deliver`:
- No media: `SendMessage{ChatID, Text, Entities, LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: &true}}`. Empty text and no media → no-op.
- Append `Post.Skipped` note (plain line) to text if set.
- Single media, per kind: `SendPhoto/SendVideo(+Width/Height/Duration, SupportsStreaming)/SendDocument/SendAudio/SendVoice/SendAnimation/SendSticker/SendVideoNote` with `models.InputFileUpload{Filename, Data: bytes.NewReader(data)}` — build a NEW reader on every attempt. Caption + CaptionEntities if UTF-16 length ≤ 1024 and kind supports captions (not sticker/videonote); otherwise send media bare, then text as a separate message.
- Album (len(Media) > 1): `SendMediaGroup` chunks of ≤10 with `InputMediaPhoto/Video/Document/Audio{Media: "attach://<unique name>", MediaAttachment: reader}`. Telegram rules: document-only and audio-only groups cannot mix with others; if kinds are incompatible, fall back to sending items one by one. Caption on first item (same 1024 rule).
- Spoiler → `HasSpoiler` where supported.
- Retry loop (max 5): `*bot.TooManyRequestsError` → sleep RetryAfter+1s; `*bot.MigrateError` → chatID = MigrateToChatID, continue, return new id; `errors.Is(err, bot.ErrorForbidden|ErrorBadRequest|ErrorUnauthorized|ErrorNotFound)` → permanent, return; other (network) → backoff 2s·attempt. Honor ctx.
- Unit-test: UTF-16 length helper, album compatibility grouping, caption-fits logic.

## internal/control (UI)

`New(b *bot.Bot, st model.Store, rd model.Reader, password string, log *slog.Logger) *Control`. Implements `model.Prompter`. `Register()` wires handlers on `b` (default handler dispatches). Also needs `Start(ctx)` not required (main starts `b.Start`). Construct order in main: bot → control (needs reader late) — provide `SetReader(model.Reader)` to break the cycle.

Access: owner id in kv `owner_id`. `/login <password>` (any chat; private only): constant-time compare with password → set owner, delete the user's message, reply "ok". Updates from non-owner users are ignored silently (except /login). `/start` (owner) → main menu.

Screens (all edit one message via `EditMessageText`; callback_data ≤ 64 bytes; always `AnswerCallbackQuery`; escape nothing — plain text only, no ParseMode):
- `m` main: reader status line; buttons [📥 Sources][📤 Targets][🔑 Login reader (only if not logged in)][🔄 Refresh].
- `s` sources list (paginated 8): each → `sd:<id>`; [➕ Add source] → `ap:<page>`; [⬅ Back].
- `ap:<page>` picker of `rd.ListChannels` minus existing sources; item → `as:<channelID>` (re-fetch list, find, `rd.AddSource`, go to `sd`).
- `sd:<id>` source detail: for every target a toggle button `✅ Title` (route exists) / `⬜ Title` → `rt:<src>:<tgt>` (create route, open `rd:`; if exists open `rd:`); [🗑 Remove source] → `xs:<id>` then confirm `xsy:<id>` (calls `rd.Reload`).
- `rd:<src>:<tgt>` route detail: shows allow/block keywords and paused state; buttons [✏️ Allow]→`ka:` [✏️ Block]→`kb:` [⏸ Pause/▶ Resume]→`kp:` [🗑 Remove route]→`kx:` [⬅ Back]. Every route/source change calls `rd.Reload`.
- `ka/kb:<src>:<tgt>`: set pending text input; prompt "Send keywords separated by commas, or `-` to clear".
- `t` targets list (chats the bot is in); item → `td:<id>` detail with [🗑 Remove] (confirm). Empty state text: "Add this bot as admin to a group/channel and it appears here."
- `lg` login: calls `rd.RequestLogin()`, shows "Follow prompts".
- Targets auto-registered from `update.MyChatMember`: new status administrator/member in group/supergroup/channel → `UpsertTarget`; left/kicked → `DeleteTarget`. (Channels: bot must be admin.) Ignore private chats. Notify owner "Added to <title>".

Pending-input (pending.go): one pending per owner in a mutex-guarded struct: kinds `allow|block` (route) and `ask` (Prompter; holds `chan string`). A text message from owner with pending set consumes it. `Ask(ctx, kind)`: send prompt to owner ("Send phone number with country code, e.g. +62812...", "Send login code with dashes between digits, e.g. 1-2-3-4-5 (Telegram cancels codes sent as plain digits)", "Send 2FA password"), wait on chan or ctx; delete the owner's answer message afterwards; timeout 5 min → error.

Message text strings: English, short. Pure helper functions for pagination & keyboard building get unit tests.

## internal/health

`Serve(ctx, addr string, st model.Store) error`: `GET /healthz` → 200 `ok` if `st.Ping` (2s timeout) ok else 503. `Probe(addr string) int` for the subcommand: HTTP GET `http://127.0.0.1<port>/healthz`, return 0/1.

## cmd/forwarder/main.go

- `forwarder healthcheck` → `os.Exit(health.Probe(...))`.
- Else: slog JSON logger; `signal.NotifyContext(SIGINT, SIGTERM)`; `config.Load`; `store.New`; `AcquireSingleton` (log "waiting for singleton lock" while blocked; if `lost` closes → cancel ctx and exit 1); `bot.New(token, bot.WithErrorsHandler(log), bot.WithAllowedUpdates{"message","callback_query","my_chat_member"}...)` (check actual option/type names in v1.31.0 `options.go`); construct sender → control → reader (reader gets control as Prompter); `control.SetReader`; `control.Register`; run in an errgroup-style set: `b.Start(ctx)`, `reader.Run(ctx)`, `health.Serve`. Each goroutine wrapped with panic recovery + restart loop except on ctx cancel. Graceful shutdown: cancel ctx, wait ≤10s.

## Deploy

- `Dockerfile`: `golang:1.27-alpine` build, `CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /forwarder ./cmd/forwarder`; final `gcr.io/distroless/static-debian12:nonroot`; `ENTRYPOINT ["/forwarder"]`; `HEALTHCHECK CMD ["/forwarder","healthcheck"]`.
- `stack.yml` (Swarm, compose v3.8): service `forwarder`, image `registry.int.flappeh.my.id/forwarderbot:latest`, `replicas: 1`, `update_config: {order: stop-first}`, `restart_policy: {condition: any, delay: 5s}`, secrets `tg_api_hash`, `tg_bot_token`, `bot_password`, `database_url` (via `*_FILE` env), plain env `API_ID`, `HEALTH_ADDR`, resources limit 128M, healthcheck. No placement constraint needed (state in Postgres).
- `.env.example`, `.dockerignore`, `.gitignore` (bin, .env, *.exe), `README.md` (setup: create bot, get api_id/hash, secrets creation commands, deploy command, first-run flow: `/login <pw>` → Login reader → add source → add bot to target group → toggle route).

## Quality gate (integrator)

`go build ./... && go vet ./... && go test ./...` all green. No worker may add deps beyond go.mod without telling the orchestrator.
