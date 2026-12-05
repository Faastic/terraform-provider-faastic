// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// DefaultPollInterval is used when PollOptions.Interval is not set.
const DefaultPollInterval = 3 * time.Second

// transientPollBudget is how long an unbroken streak of transient poll
// failures may last before Poll gives up: an API that restarts behind the
// edge takes a while, and the platform's job goes on meanwhile.
const transientPollBudget = 2 * time.Minute

// isTransientPollError reports a poll failure worth polling again after: a
// transport error (no HTTP status), a 5xx or a 429. Any other 4xx will not
// change by waiting.
func isTransientPollError(err error) bool {
	var perm *PermanentError
	if errors.As(err, &perm) {
		return false
	}
	s := StatusOf(err)
	return s == 0 || s >= 500 || s == http.StatusTooManyRequests
}

// PermanentError ends a Poll at once: the state polled for will not come
// (provisioning failed, say).
type PermanentError struct{ Msg string }

func (e *PermanentError) Error() string { return e.Msg }

// PollOptions tunes Poll.
type PollOptions struct {
	Interval time.Duration // default DefaultPollInterval
	// What names the thing waited for in a timeout error ("service <id> to become active").
	What string
}

// PollTimeoutError is a Poll whose context expired before check reported done.
type PollTimeoutError struct {
	What       string
	LastStatus string
}

func (e *PollTimeoutError) Error() string {
	msg := "timed out waiting for " + e.What
	if e.LastStatus != "" {
		msg += "; last status " + e.LastStatus
	}
	return msg
}

// Unwrap makes errors.Is(err, context.DeadlineExceeded) true.
func (e *PollTimeoutError) Unwrap() error { return context.DeadlineExceeded }

// Poll calls check every interval until it reports done or returns a
// non-transient error, or until ctx ends. check returns a short status for
// messages. Transient errors (transport, 5xx, 429) are tolerated for up to
// two minutes in a row. The first check runs at once.
func (c *Client) Poll(ctx context.Context, opts PollOptions, check func(ctx context.Context) (done bool, status string, err error)) error {
	interval := opts.Interval
	if interval <= 0 {
		interval = DefaultPollInterval
	}
	var lastStatus string
	var transientSince time.Time
	for {
		done, status, err := check(ctx)
		switch {
		case err == nil:
			transientSince = time.Time{}
			if status != "" {
				lastStatus = status
			}
			if done {
				return nil
			}
		case ctx.Err() != nil:
			// fall through to the context check below
		case !isTransientPollError(err):
			return err
		default:
			if transientSince.IsZero() {
				transientSince = c.now()
			} else if c.now().Sub(transientSince) > transientPollBudget {
				return fmt.Errorf("waiting for %s: %w", opts.What, err)
			}
		}
		if serr := c.sleep(ctx, interval); serr != nil {
			if errors.Is(serr, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return &PollTimeoutError{What: opts.What, LastStatus: lastStatus}
			}
			return serr
		}
	}
}
