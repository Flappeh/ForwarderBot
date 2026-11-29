package control

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	kindAllow = "allow"
	kindBlock = "block"
	kindAsk   = "ask"

	askTimeout = 5 * time.Minute
)

// pending is the one text input the owner is expected to send next.
type pending struct {
	kind     string
	src, tgt int64
	chat     int64 // chat of the screen to re-render (allow/block)
	msg      int
	ans      chan string // ask only, buffered 1
}

func (c *Control) setPending(p *pending) {
	c.mu.Lock()
	c.pend = p
	c.mu.Unlock()
}

// takePending returns and clears the pending input, nil if none.
func (c *Control) takePending() *pending {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.pend
	c.pend = nil
	return p
}

// clearKeywordPending cancels an allow/block prompt; an Ask in progress is kept.
func (c *Control) clearKeywordPending() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pend != nil && c.pend.kind != kindAsk {
		c.pend = nil
	}
}

// clearAsk drops p if it is still the pending input.
func (c *Control) clearAsk(p *pending) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pend == p {
		c.pend = nil
	}
}

// parseKeywords splits "a, b,c" into keywords; "-" clears the list.
func parseKeywords(text string) []string {
	if strings.TrimSpace(text) == "-" {
		return nil
	}
	var out []string
	for _, k := range strings.Split(text, ",") {
		if k = strings.TrimSpace(k); k != "" {
			out = append(out, k)
		}
	}
	return out
}

func askPrompt(kind string) string {
	switch kind {
	case "phone":
		return "Send phone number with country code, e.g. +62812..."
	case "code":
		return "Send login code with dashes between digits, e.g. 1-2-3-4-5 (Telegram cancels codes sent as plain digits)"
	case "password":
		return "Send 2FA password"
	}
	return "Send " + kind
}

// Ask implements model.Prompter: messages the owner and blocks for the next text reply.
func (c *Control) Ask(ctx context.Context, kind string) (string, error) {
	owner, err := c.ownerID(ctx)
	if err != nil {
		return "", err
	}
	if owner == 0 {
		return "", errors.New("no owner set, send /login first")
	}
	p := &pending{kind: kindAsk, ans: make(chan string, 1)}
	c.setPending(p)
	defer c.clearAsk(p)
	c.say(ctx, owner, askPrompt(kind))

	actx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	select {
	case s := <-p.ans:
		return s, nil
	case <-actx.Done():
		return "", fmt.Errorf("ask %s: %w", kind, actx.Err())
	}
}
