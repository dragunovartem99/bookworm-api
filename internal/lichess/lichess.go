// Package lichess verifies Lichess OAuth access tokens against lichess.org.
package lichess

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

var ErrInvalidToken = errors.New("invalid lichess token")

type User struct {
	ID       string
	Username string
}

type Client struct {
	baseURL string
	http    *http.Client
}

func NewClient(baseURL string) *Client {
	return &Client{
		baseURL: baseURL,
		http:    &http.Client{Timeout: 10 * time.Second},
	}
}

// Verify asks Lichess who owns accessToken. A 401/403 from Lichess becomes
// ErrInvalidToken; network failures and 5xx answers are returned as ordinary
// errors so callers can answer 502 instead of blaming the user's token.
func (c *Client) Verify(ctx context.Context, accessToken string) (User, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/account", nil)
	if err != nil {
		return User{}, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return User{}, fmt.Errorf("call lichess: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return User{}, ErrInvalidToken
	}
	if resp.StatusCode != http.StatusOK {
		return User{}, fmt.Errorf("lichess answered status %d", resp.StatusCode)
	}

	var body struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return User{}, fmt.Errorf("decode lichess account: %w", err)
	}
	if body.ID == "" || len(body.ID) > 64 {
		return User{}, fmt.Errorf("lichess account response has no valid id")
	}
	if body.Username == "" {
		body.Username = body.ID
	}

	return User{ID: body.ID, Username: body.Username}, nil
}
