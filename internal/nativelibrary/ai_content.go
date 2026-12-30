package nativelibrary

import (
	"context"
	"errors"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

type FilterResult struct {
	Status  string `json:"status"`
	Enabled *bool  `json:"enabled,omitempty"`
}

// AIContentFilter accepts read, enable or disable with the original listener key.
// Render the returned enabled value on ok or different. Otherwise leave the
// switch unavailable until a fresh read. Never automatically repeat a change.
func AIContentFilter(current func() *deezer.Client, listener, action string) FilterResult {
	changed := FilterResult{Status: "listener"}
	c := current()
	if c == nil || listener == "" {
		return changed
	}
	filter := c.AIContentFilter()
	if session.FromIdentity(filter.Identity()).Key() != listener || current() != c {
		return changed
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var enabled bool
	var err error
	switch action {
	case "read":
		enabled, err = filter.Read(ctx)
	case "enable", "disable":
		enabled, err = filter.Set(ctx, action == "enable")
	default:
		return FilterResult{Status: "invalid"}
	}
	if current() != c || session.OwnerOf(c).Key() != listener {
		return changed
	}
	switch {
	case errors.Is(err, deezer.ErrAIContentRejected):
		return FilterResult{Status: "rejected"}
	case err != nil && action == "read":
		return FilterResult{Status: "unavailable"}
	case err != nil:
		return FilterResult{Status: "unconfirmed"}
	case action != "read" && enabled != (action == "enable"):
		return FilterResult{Status: "different", Enabled: &enabled}
	default:
		return FilterResult{Status: "ok", Enabled: &enabled}
	}
}
