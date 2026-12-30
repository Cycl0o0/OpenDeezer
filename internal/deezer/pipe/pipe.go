// Package pipe is the HTTP boundary for named Deezer GraphQL operations.
// The caller owns login, profile changes and decoding provider-specific unions.
package pipe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/fetch"
)

const (
	// login/arl takes the session cookie. login/renew, which the web player calls,
	// answers 400 to that cookie alone, with or without this query: a browser also
	// sends a refresh cookie. The query is the web player's.
	authURL = "https://auth.deezer.com/login/arl?jo=p&rto=c&i=c"
	apiURL  = "https://pipe.deezer.com/api"
)

var (
	ErrUnauthorized = errors.New("deezer graphql: authorization expired")
	ErrUnavailable  = errors.New("deezer graphql: request failed")
	ErrInvalid      = errors.New("deezer graphql: invalid response")
	ErrOperation    = errors.New("deezer graphql: result unconfirmed")
)

type Request struct {
	OperationName string         `json:"operationName"`
	Query         string         `json:"query"`
	Variables     map[string]any `json:"variables"`
}

// Renew exchanges a listener's cookie for a bearer. Never send that cookie to
// the query endpoint or carry it over a redirect.
func Renew(ctx context.Context, hc *http.Client, cookie string) (string, error) {
	if cookie == "" {
		return "", ErrUnauthorized
	}
	var reply struct {
		JWT string `json:"jwt"`
	}
	if err := post(ctx, hc, authURL, nil, "Cookie", cookie, 64<<10, &reply); err != nil {
		return "", err
	}
	if reply.JWT == "" || strings.ContainsAny(reply.JWT, " \r\n\t") {
		return "", ErrInvalid
	}
	return reply.JWT, nil
}

// Do performs one request. Transport failures and partial answers are
// ambiguous for a mutation, so this layer never replays them.
func Do(ctx context.Context, hc *http.Client, jwt string, op Request, out any) error {
	if jwt == "" {
		return ErrUnauthorized
	}
	if op.OperationName == "" || op.Query == "" {
		return ErrOperation
	}
	if op.Variables == nil {
		op.Variables = map[string]any{}
	}
	body, err := json.Marshal(op)
	if err != nil {
		return ErrOperation
	}
	var reply struct {
		Data   json.RawMessage   `json:"data"`
		Errors []json.RawMessage `json:"errors"`
	}
	if err := post(ctx, hc, apiURL, body, "Authorization", "Bearer "+jwt, 16<<20, &reply); err != nil {
		return err
	}
	if len(reply.Errors) != 0 {
		return ErrOperation
	}
	if len(reply.Data) == 0 || reply.Data[0] != '{' || json.Unmarshal(reply.Data, out) != nil {
		return ErrInvalid
	}
	return nil
}

// Server text, response bodies and transport errors may contain account data.
// Surface only the failure category, except for caller cancellation.
func post(ctx context.Context, httpClient *http.Client, url string, body []byte, header, value string, limit int64, out any) error {
	// The exchange has no body, as in the web player.
	var content io.Reader
	if body != nil {
		content = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, content)
	if err != nil {
		return ErrUnavailable
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set(header, value)
	hc := *httpClient
	hc.Jar = nil
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return ErrUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		return ErrUnavailable
	}
	b, err := fetch.ReadAll(resp.Body, limit)
	if err != nil || json.Unmarshal(b, out) != nil {
		return ErrInvalid
	}
	return nil
}
