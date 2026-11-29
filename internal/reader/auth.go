package reader

import (
	"context"
	"errors"
	"strings"

	"github.com/flappeh/forwarderbot/internal/model"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
)

// authenticator answers gotd's login prompts through the owner's Prompter.
type authenticator struct {
	pr model.Prompter
}

func newAuthenticator(pr model.Prompter) auth.UserAuthenticator {
	return &authenticator{pr: pr}
}

func (a *authenticator) Phone(ctx context.Context) (string, error) {
	v, err := a.pr.Ask(ctx, "phone")
	return strings.TrimSpace(v), err
}

func (a *authenticator) Password(ctx context.Context) (string, error) {
	return a.pr.Ask(ctx, "password")
}

// Code keeps digits only: the owner types 1-2-3-4-5 so Telegram does not invalidate a plain code.
func (a *authenticator) Code(ctx context.Context, _ *tg.AuthSentCode) (string, error) {
	v, err := a.pr.Ask(ctx, "code")
	if err != nil {
		return "", err
	}
	code := codeDigits(v)
	if code == "" {
		return "", errors.New("login code has no digits")
	}
	return code, nil
}

func (a *authenticator) AcceptTermsOfService(_ context.Context, tos tg.HelpTermsOfService) error {
	return &auth.SignUpRequired{TermsOfService: tos}
}

func (a *authenticator) SignUp(_ context.Context) (auth.UserInfo, error) {
	return auth.UserInfo{}, errors.New("sign-up is not supported; create the account in the Telegram app first")
}

func codeDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}
