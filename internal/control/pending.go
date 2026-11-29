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

// Keypad keys: the callback data is "kp:<key>". Digits are "0".."9".
const (
	kpBack   = "b"
	kpOK     = "ok"
	kpCancel = "x"

	maxCodeDigits = 8 // Telegram login codes are 5 digits; extra presses are ignored
	codeLen       = 5 // placeholders shown until the code is this long
)

// pending is the one input the owner is expected to send next.
type pending struct {
	kind     string
	src, tgt int64
	chat     int64       // chat of the screen to re-render (allow/block, keypad)
	msg      int         // allow/block screen, or the keypad message
	ans      chan string // ask only, buffered 1; "" means cancelled
	keypad   bool        // code entry: taps on the keypad, text is not accepted
	digits   string      // keypad only, guarded by Control.mu
}

// applyKey returns the digits after one keypad press. Digits are ASCII, so byte slicing is safe.
func applyKey(digits, key string) string {
	switch {
	case key == kpBack:
		if digits == "" {
			return ""
		}
		return digits[:len(digits)-1]
	case len(key) == 1 && key[0] >= '0' && key[0] <= '9':
		if len(digits) >= maxCodeDigits {
			return digits
		}
		return digits + key
	}
	return digits
}

// keypadData is the callback data for one keypad key.
func keypadData(key string) string { return "kp:" + key }

// parseKeypad returns the key of a keypad callback. Pause callbacks "kp:<src>:<tgt>" are not keypad ones.
func parseKeypad(s string) (string, bool) {
	key, ok := strings.CutPrefix(s, "kp:")
	if !ok || strings.Contains(key, ":") {
		return "", false
	}
	switch key {
	case kpBack, kpOK, kpCancel:
		return key, true
	}
	if len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
		return key, true
	}
	return "", false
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
		return "Enter the login code with the keypad below."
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
	p := &pending{kind: kindAsk, ans: make(chan string, 1), chat: owner, keypad: kind == "code"}
	if p.keypad {
		// Sent before the pending is set: no tap can reach a message the owner has not seen.
		m, err := c.show(ctx, ref{chat: owner}, keypadScreen(""))
		if err != nil {
			return "", err
		}
		p.msg = m
	} else {
		c.say(ctx, owner, askPrompt(kind))
	}
	c.setPending(p)
	defer c.clearAsk(p)

	actx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	select {
	case s := <-p.ans:
		if s == "" {
			return "", fmt.Errorf("ask %s: cancelled", kind)
		}
		return s, nil
	case <-actx.Done():
		if p.keypad {
			c.finish(ctx, ref{chat: owner, msg: p.msg}, "Code entry timed out.")
		}
		return "", fmt.Errorf("ask %s: %w", kind, actx.Err())
	}
}

// finish replaces a keypad message with a final line and drops its keyboard.
func (c *Control) finish(ctx context.Context, r ref, text string) {
	if _, err := c.show(ctx, r, Screen{Text: text}); err != nil {
		c.log.Warn("control keypad finish failed", "err", err)
	}
}

// keypadPress handles one tap on the code keypad; r is the message that was tapped.
func (c *Control) keypadPress(ctx context.Context, r ref, key string) error {
	c.mu.Lock()
	p := c.pend
	if p == nil || !p.keypad {
		c.mu.Unlock()
		return errors.New("no code prompt open")
	}
	if p.msg != r.msg {
		c.mu.Unlock()
		return errors.New("this keypad is out of date")
	}
	switch key {
	case kpOK:
		if p.digits == "" {
			c.mu.Unlock()
			return errors.New("enter the code first")
		}
		c.pend = nil
		code := p.digits
		c.mu.Unlock()
		p.ans <- code // buffered; only one tap can take the pending above
		c.finish(ctx, r, "Code submitted")
	case kpCancel:
		c.pend = nil
		c.mu.Unlock()
		p.ans <- ""
		c.finish(ctx, r, "Login cancelled")
	default:
		p.digits = applyKey(p.digits, key)
		digits := p.digits
		c.mu.Unlock()
		_, err := c.show(ctx, r, keypadScreen(digits))
		return err
	}
	return nil
}

// keypadOpen reports whether a code keypad is waiting; owner text is then not an input.
func (c *Control) keypadOpen() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pend != nil && c.pend.keypad
}
