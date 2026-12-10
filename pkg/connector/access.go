package connector

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

// LoginCheck makes the bridge invite-only: before it starts a sign-in it
// asks a service whether the Matrix account may use the bridge. An empty
// URL turns the check off, and everyone the bridge permissions let in may
// sign in.
//
// The service answers POST {"matrix_user_id": "@a:b", "network":
// "kleinanzeigen"} (with "Authorization: Bearer <token>" when a token is
// set) with {"allowed": true|false}. Any other answer, or none, refuses the
// sign-in, so an outage never opens the bridge.
type LoginCheck struct {
	URL   string `yaml:"url"`
	Token string `yaml:"token"`
}

// ErrNotInvited is what a sign-in gets when the account may not use the
// bridge.
var ErrNotInvited = mautrix.MForbidden.WithMessage(
	"Kleinanzeigen on this server is invite-only, and this account has not been invited.",
)

// ErrCheckFailed is what a sign-in gets when the check could not be made.
var ErrCheckFailed = mautrix.MUnknown.WithStatus(http.StatusServiceUnavailable).WithMessage(
	"Could not check whether this account may use Kleinanzeigen. Try again later.",
)

var loginCheckClient = &http.Client{Timeout: 10 * time.Second}

// mayLogIn reports nil when [user] may start a sign-in.
func (c *LoginCheck) mayLogIn(ctx context.Context, user id.UserID) error {
	if c == nil || strings.TrimSpace(c.URL) == "" {
		return nil
	}
	body, _ := json.Marshal(map[string]string{
		"matrix_user_id": string(user),
		"network":        "kleinanzeigen",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSpace(c.URL), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w (%v)", ErrCheckFailed, err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := loginCheckClient.Do(req)
	if err != nil {
		return ErrCheckFailed
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ErrCheckFailed
	}
	var answer struct {
		Allowed *bool `json:"allowed"`
	}
	if json.NewDecoder(resp.Body).Decode(&answer) != nil || answer.Allowed == nil {
		return ErrCheckFailed
	}
	if !*answer.Allowed {
		return ErrNotInvited
	}
	return nil
}
