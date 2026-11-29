package reader

import (
	"errors"
	"testing"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"github.com/flappeh/forwarderbot/internal/model"
)

func TestNeedsRelogin(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		authorized bool
		want       bool
	}{
		{"authorized, no error", nil, true, false},
		{"not authorized, no error", nil, false, true},
		{"transient network error", errors.New("connection reset"), false, false},
		{"flood wait is not relogin", tgerr.New(420, "FLOOD_WAIT_30"), true, false},
		{"unregistered key", tgerr.New(401, "AUTH_KEY_UNREGISTERED"), false, true},
		{"revoked", tgerr.New(401, "SESSION_REVOKED"), false, true},
		{"expired", tgerr.New(401, "SESSION_EXPIRED"), false, true},
		{"deactivated", tgerr.New(401, "USER_DEACTIVATED"), false, true},
		{"duplicated key", tgerr.New(406, "AUTH_KEY_DUPLICATED"), false, true},
		{"wrapped revoked", errors.Join(errors.New("probe"), tgerr.New(401, "SESSION_REVOKED")), false, true},
		{"unrelated rpc error", tgerr.New(500, "INTERNAL"), false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := needsRelogin(tc.err, tc.authorized); got != tc.want {
				t.Fatalf("needsRelogin(%v, %v) = %v, want %v", tc.err, tc.authorized, got, tc.want)
			}
		})
	}
}

func TestNotifyThrottle(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	th := &notifyThrottle{now: func() time.Time { return now }, every: 6 * time.Hour}
	if !th.allow() {
		t.Fatal("first event must pass")
	}
	now = now.Add(5 * time.Hour)
	if th.allow() {
		t.Fatal("event within 6h must be suppressed")
	}
	now = now.Add(time.Hour)
	if !th.allow() {
		t.Fatal("event at 6h must pass")
	}
	if th.allow() {
		t.Fatal("event right after a pass must be suppressed")
	}
	th.reset()
	if !th.allow() {
		t.Fatal("event after reset must pass immediately")
	}
}

func TestIsSkipped(t *testing.T) {
	var seen idSet
	seen.add(105)
	tests := []struct {
		name  string
		floor int
		id    int
		want  bool
	}{
		{"at floor", 100, 100, true},
		{"below floor", 100, 99, true},
		{"above floor fresh", 100, 101, false},
		{"seen above floor", 100, 105, true},
		{"unseen above floor", 100, 106, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isSkipped(tc.floor, &seen, tc.id); got != tc.want {
				t.Fatalf("isSkipped(%d, %d) = %v, want %v", tc.floor, tc.id, got, tc.want)
			}
		})
	}
}

func TestNextFloor(t *testing.T) {
	if got := nextFloor(10, 5); got != 10 {
		t.Fatalf("lower id moved floor: %d", got)
	}
	if got := nextFloor(10, 12); got != 12 {
		t.Fatalf("higher id: got %d want 12", got)
	}
}

func TestMarkProcessed(t *testing.T) {
	var seen idSet
	msgs := []*tg.Message{{ID: 105}, {ID: 103}}
	if got := markProcessed(100, &seen, msgs); got != 105 {
		t.Fatalf("floor = %d, want 105", got)
	}
	if !seen.has(103) || !seen.has(105) {
		t.Fatal("processed ids must be recorded as seen")
	}
	if got := markProcessed(200, &seen, []*tg.Message{{ID: 150}}); got != 200 {
		t.Fatalf("floor regressed to %d, want 200", got)
	}
	// A message skipped while inactive must not replay once a route is enabled.
	if !isSkipped(105, &seen, 103) {
		t.Fatal("skipped id must not be processed again")
	}
}

func TestIDSetBounded(t *testing.T) {
	var s idSet
	for i := 1; i <= seenCap+10; i++ {
		s.add(i)
		s.add(i) // duplicate is a no-op
	}
	if len(s.m) != seenCap || len(s.order) != seenCap {
		t.Fatalf("size m=%d order=%d, want %d", len(s.m), len(s.order), seenCap)
	}
	if s.has(1) || !s.has(seenCap+10) {
		t.Fatal("oldest entries must be evicted first")
	}
}

func TestAddUniqueMsg(t *testing.T) {
	var msgs []*tg.Message
	msgs = addUniqueMsg(msgs, &tg.Message{ID: 1, GroupedID: 7})
	msgs = addUniqueMsg(msgs, &tg.Message{ID: 2, GroupedID: 7})
	msgs = addUniqueMsg(msgs, &tg.Message{ID: 2, GroupedID: 7})
	if len(msgs) != 2 {
		t.Fatalf("got %d msgs, want 2", len(msgs))
	}
}

func TestRoutesFor(t *testing.T) {
	rs := []model.Route{
		{TargetID: 1},                          // no filters
		{TargetID: 2, Allow: []string{"btc"}},  // allow hit
		{TargetID: 3, Allow: []string{"eth"}},  // allow miss
		{TargetID: 4, Block: []string{"spam"}}, // block hit
		{TargetID: 5, Paused: true},            // paused
		{TargetID: 6, Allow: []string{"btc"}, Block: []string{"scam"}},
	}
	tests := []struct {
		text string
		want []int64
	}{
		{"btc price up", []int64{1, 2, 4, 6}},
		{"spam btc", []int64{1, 2, 6}},
		{"plain text", []int64{1, 4}},
		{"btc scam alert", []int64{1, 2, 4}},
	}
	for _, tc := range tests {
		got := routesFor(rs, tc.text)
		var ids []int64
		for _, r := range got {
			ids = append(ids, r.TargetID)
		}
		if !equalIDs(ids, tc.want) {
			t.Errorf("routesFor(%q) = %v, want %v", tc.text, ids, tc.want)
		}
	}
}

func TestAnyAndActiveRoutes(t *testing.T) {
	if anyActive(nil) {
		t.Fatal("no routes must not be active")
	}
	paused := []model.Route{{Paused: true}}
	if anyActive(paused) || len(activeRoutes(paused)) != 0 {
		t.Fatal("paused-only routes must not be active")
	}
	mixed := []model.Route{{Paused: true}, {TargetID: 9}}
	if !anyActive(mixed) || len(activeRoutes(mixed)) != 1 {
		t.Fatal("one unpaused route must make the source active")
	}
}

func TestMessagesAbove(t *testing.T) {
	raw := []tg.MessageClass{
		&tg.Message{ID: 103},
		&tg.MessageService{ID: 102},
		&tg.Message{ID: 100},
		&tg.Message{ID: 101},
	}
	got := messagesAbove(raw, 100)
	if len(got) != 2 || got[0].ID != 101 || got[1].ID != 103 {
		t.Fatalf("got %+v, want ids [101 103]", got)
	}
	if maxID(got) != 103 {
		t.Fatalf("maxID = %d, want 103", maxID(got))
	}
	if maxIDOf(raw) != 103 {
		t.Fatalf("maxIDOf = %d, want 103", maxIDOf(raw))
	}
}

func equalIDs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestChannelPts(t *testing.T) {
	if _, ok := channelPts(nil); ok {
		t.Error("nil reply: want ok=false")
	}
	if _, ok := channelPts(&tg.MessagesChatFull{FullChat: &tg.ChatFull{}}); ok {
		t.Error("non-channel full chat: want ok=false")
	}
	pts, ok := channelPts(&tg.MessagesChatFull{FullChat: &tg.ChannelFull{Pts: 42}})
	if !ok || pts != 42 {
		t.Errorf("channelPts = %d, %v; want 42, true", pts, ok)
	}
}
