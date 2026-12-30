package deezer

import (
	"context"
	"errors"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer/pipe"
)

// GraphQL runs a named operation and decodes the data object into out.
// Pass the caller context, a constant document and separate variables. Each
// operation checks its own domain result, including errors inside unions.
func (c *Client) GraphQL(ctx context.Context, op pipe.Request, out any) error {
	return c.graphFor(ctx, c.current(), op, out)
}

func (c *Client) graphFor(ctx context.Context, listener session, op pipe.Request, out any) error {
	if listener.userID == "" || listener.apiToken == "" || listener.sid == "" {
		return pipe.ErrUnauthorized
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := c.graphAttempt(ctx, listener, op, out)
		if !errors.Is(err, pipe.ErrUnauthorized) || attempt > 0 {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		fresh, err := c.renew(listener)
		if err != nil {
			return err
		}
		listener = fresh
	}
	return pipe.ErrUnauthorized
}

// SwitchProfile also serializes on loginMu. Keep the cookie exchange and
// operation together, then release the lock before a gateway renewal.
func (c *Client) graphAttempt(ctx context.Context, listener session, op pipe.Request, out any) error {
	c.loginMu.Lock()
	defer c.loginMu.Unlock()
	return c.graphAttemptLocked(ctx, listener, op, out)
}

// The caller holds loginMu across authorization and dispatch.
func (c *Client) graphAttemptLocked(ctx context.Context, listener session, op pipe.Request, out any) error {
	current := c.current()
	if !current.sameListener(listener) {
		return errListenerChanged
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.pipeToken == "" {
		token, err := pipe.Renew(ctx, c.http, sessionCookie(current.arl, current.sid))
		if err != nil {
			return err
		}
		c.pipeToken = token
	}
	err := pipe.Do(ctx, c.http, c.pipeToken, op, out)
	// Even an HTTP 200 envelope can carry an authentication failure. Mint
	// a fresh bearer for the next operation without replaying this one.
	if errors.Is(err, pipe.ErrUnauthorized) || errors.Is(err, pipe.ErrOperation) {
		c.pipeToken = ""
	}
	return err
}
