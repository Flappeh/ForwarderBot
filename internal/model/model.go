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
	DeleteTarget(ctx context.Context, id int64) error            // cascades routes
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
