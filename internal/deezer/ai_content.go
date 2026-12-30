package deezer

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer/pipe"
)

// These account operations take empty variables. The session selects the listener.
const disableFilterAIContentDocument = `mutation DisableFilterAIContent {
  disableFilterAIContent {
    ... on DisableFilterAIContentOutput {
      settings {
        id
        isFilterAIContentEnabled
        __typename
      }
      __typename
    }
    ... on DisableFilterAIContentError {
      isDisableFilterAIContentFailed
      __typename
    }
    __typename
  }
}`

const enableFilterAIContentDocument = `mutation EnableFilterAIContent {
  enableFilterAIContent {
    ... on EnableFilterAIContentOutput {
      settings {
        id
        isFilterAIContentEnabled
        __typename
      }
      __typename
    }
    ... on EnableFilterAIContentError {
      isEnableFilterAIContentFailed
      __typename
    }
    __typename
  }
}`

const isFilterAIContentEnabledDocument = `query IsFilterAIContentEnabled {
  me {
    id
    settings {
      id
      isFilterAIContentEnabled
      __typename
    }
    __typename
  }
}`

var (
	// ErrAIContentRejected indicates an explicit failure from the requested mutation.
	ErrAIContentRejected = errors.New("AI content filter change rejected")
	// ErrAIContentUnknown means the service did not return a usable setting.
	ErrAIContentUnknown = errors.New("AI content filter state unavailable")
)

// AIContentFilter is bound to the listener who opened Settings.
type AIContentFilter struct {
	listener LibraryReader
	epoch    uint64
}

func (c *Client) AIContentFilter() AIContentFilter {
	epoch := c.filterEpoch.Load()
	return AIContentFilter{listener: c.LibraryReader(), epoch: epoch}
}

func (f AIContentFilter) Identity() (root, profile string) {
	return f.listener.root, f.listener.profile
}

type aiSettings struct {
	ID      json.Number     `json:"id"`
	Enabled json.RawMessage `json:"isFilterAIContentEnabled"`
}

func (s aiSettings) value() (bool, error) {
	if !libraryID(s.ID.String()) {
		return false, ErrAIContentUnknown
	}
	switch string(s.Enabled) {
	case "true", `"true"`:
		return true, nil
	case "false", `"false"`:
		return false, nil
	default:
		return false, ErrAIContentUnknown
	}
}

func (f AIContentFilter) snapshot() (session, error) {
	if f.listener.client == nil || f.epoch != f.listener.client.filterEpoch.Load() {
		return session{}, errListenerChanged
	}
	return f.listener.snapshot()
}

// Read returns the account setting. Discard the boolean on any error.
func (f AIContentFilter) Read(ctx context.Context) (bool, error) {
	s, err := f.snapshot()
	if err != nil {
		return false, err
	}
	var data struct {
		Me struct {
			ID       json.Number `json:"id"`
			Settings aiSettings  `json:"settings"`
		} `json:"me"`
	}
	op := pipe.Request{OperationName: "IsFilterAIContentEnabled", Query: isFilterAIContentEnabledDocument}
	err = f.listener.client.graphFor(ctx, s, op, &data)
	if _, changed := f.snapshot(); changed != nil {
		return false, changed
	}
	if err != nil {
		return false, err
	}
	if data.Me.ID.String() != s.userID {
		return false, ErrAIContentUnknown
	}
	return data.Me.Settings.value()
}

// Set returns the actual setting, which may differ from the requested value.
// On error discard the boolean and read again before allowing another edit.
func (f AIContentFilter) Set(ctx context.Context, enabled bool) (bool, error) {
	s, err := f.snapshot()
	if err != nil {
		return false, err
	}
	op := pipe.Request{OperationName: "DisableFilterAIContent", Query: disableFilterAIContentDocument}
	field := "disableFilterAIContent"
	if enabled {
		op = pipe.Request{OperationName: "EnableFilterAIContent", Query: enableFilterAIContentDocument}
		field = "enableFilterAIContent"
	}
	var data map[string]struct {
		Type          string      `json:"__typename"`
		Settings      *aiSettings `json:"settings"`
		EnableFailed  *bool       `json:"isEnableFilterAIContentFailed"`
		DisableFailed *bool       `json:"isDisableFilterAIContentFailed"`
	}
	// A lost response can follow a successful write. Never replay a mutation.
	c := f.listener.client
	c.loginMu.Lock()
	defer c.loginMu.Unlock()
	if f.epoch != c.filterEpoch.Load() {
		return false, errListenerChanged
	}
	err = c.graphAttemptLocked(ctx, s, op, &data)
	if f.epoch != c.filterEpoch.Load() {
		return false, errListenerChanged
	}
	if err != nil {
		return false, err
	}
	result := data[field]
	failure, other := result.DisableFailed, result.EnableFailed
	if enabled {
		failure, other = other, failure
	}
	switch result.Type {
	case op.OperationName + "Output":
		if result.Settings != nil && failure == nil && other == nil {
			return result.Settings.value()
		}
	case op.OperationName + "Error":
		if failure != nil && *failure && other == nil && result.Settings == nil {
			return false, ErrAIContentRejected
		}
	}
	return false, ErrAIContentUnknown
}
