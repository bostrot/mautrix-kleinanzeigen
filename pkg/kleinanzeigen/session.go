// Package kleinanzeigen is a small client for the Kleinanzeigen web messagebox.
//
// The website signs people in through Auth0 (login.kleinanzeigen.de) and keeps
// the session in two HttpOnly cookies on www.kleinanzeigen.de: access_token
// (a JWT that lives a day) and refresh_token (a year). Any request to the
// website with a valid refresh_token renews access_token. The messagebox API on
// gateway.kleinanzeigen.de takes a short-lived bearer JWT that the website hands
// out at /m-access-token.json, in the Authorization response header.
package kleinanzeigen

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	// WebBaseURL is the Kleinanzeigen website. Variables so tests can point
	// them at a local server.
	WebBaseURL = "https://www.kleinanzeigen.de"
	// GatewayBaseURL hosts the messagebox API.
	GatewayBaseURL = "https://gateway.kleinanzeigen.de"
	// LoginBaseURL is the Auth0 tenant behind the website's login page.
	LoginBaseURL = "https://login.kleinanzeigen.de"
)

// UserAgent is sent with every request. The website and the gateway sit
// behind a bot filter that is happier with a browser user agent.
const UserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36"

// SessionCookies are the cookies that carry a signed-in session. Other cookies
// the website sets (bot filter, consent, tracking) are not needed.
var SessionCookies = []string{"access_token", "refresh_token"}

// ErrLoggedOut means the session cookies no longer give a token: the person
// has to sign in again.
var ErrLoggedOut = errors.New("kleinanzeigen session expired")

// HTTPError is a non-2xx response.
type HTTPError struct {
	Status int
	URL    string
	Body   string
}

func (e *HTTPError) Error() string {
	body := e.Body
	if len(body) > 300 {
		body = body[:300] + "…"
	}
	return fmt.Sprintf("HTTP %d from %s: %s", e.Status, e.URL, strings.TrimSpace(body))
}

// Session is a signed-in Kleinanzeigen web session.
type Session struct {
	HTTP *http.Client
	// OnCookiesChanged is called (without locks held) after the website
	// rotated a session cookie, so the new values can be persisted.
	OnCookiesChanged func(cookies map[string]string)

	mu          sync.Mutex
	cookies     map[string]string
	bearer      string
	bearerUntil time.Time
	userID      string
}

// NewSession creates a session from its cookies (at least refresh_token or
// access_token).
func NewSession(cookies map[string]string) *Session {
	s := &Session{
		HTTP:    &http.Client{Timeout: 60 * time.Second},
		cookies: make(map[string]string),
	}
	for _, name := range SessionCookies {
		if v := cookies[name]; v != "" {
			s.cookies[name] = v
		}
	}
	if uid := userIDFromJWT(s.cookies["access_token"]); uid != "" {
		s.userID = uid
	}
	return s
}

// Cookies returns a copy of the session cookies.
func (s *Session) Cookies() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.cookies)
}

// UserID is the numeric Kleinanzeigen user ID, known after the first token.
func (s *Session) UserID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.userID
}

func (s *Session) cookieHeader() string {
	parts := make([]string, 0, len(s.cookies))
	for k, v := range s.cookies {
		parts = append(parts, k+"="+v)
	}
	sort.Strings(parts)
	return strings.Join(parts, "; ")
}

// Token returns a valid gateway bearer token ("Bearer ey…"), fetching a new
// one when the cached one is about to expire.
func (s *Session) Token(ctx context.Context) (string, error) {
	s.mu.Lock()
	if s.bearer != "" && time.Until(s.bearerUntil) > 5*time.Minute {
		tok := s.bearer
		s.mu.Unlock()
		return tok, nil
	}
	s.mu.Unlock()
	return s.refreshToken(ctx)
}

// InvalidateToken drops the cached bearer token, e.g. after a 401.
func (s *Session) InvalidateToken() {
	s.mu.Lock()
	s.bearer = ""
	s.mu.Unlock()
}

func (s *Session) refreshToken(ctx context.Context) (string, error) {
	s.mu.Lock()
	cookie := s.cookieHeader()
	s.mu.Unlock()
	if cookie == "" {
		return "", ErrLoggedOut
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, WebBaseURL+"/m-access-token.json", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Cookie", cookie)
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	changed := s.absorbCookies(resp)

	token := resp.Header.Get("Authorization")
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden ||
		(resp.StatusCode == http.StatusOK && token == "") {
		return "", fmt.Errorf("%w (HTTP %d)", ErrLoggedOut, resp.StatusCode)
	} else if resp.StatusCode >= 300 {
		return "", &HTTPError{Status: resp.StatusCode, URL: req.URL.String(), Body: string(body)}
	}
	var payload struct {
		Expiration int64 `json:"expiration"`
	}
	_ = json.Unmarshal(body, &payload)
	until := time.Now().Add(30 * time.Minute)
	if payload.Expiration > 0 {
		until = time.UnixMilli(payload.Expiration)
	}

	s.mu.Lock()
	s.bearer = token
	s.bearerUntil = until
	if uid := userIDFromJWT(strings.TrimPrefix(token, "Bearer ")); uid != "" {
		s.userID = uid
	}
	cookies := maps.Clone(s.cookies)
	s.mu.Unlock()

	if changed && s.OnCookiesChanged != nil {
		s.OnCookiesChanged(cookies)
	}
	return token, nil
}

// absorbCookies keeps session cookies the website set on resp and reports
// whether any changed.
func (s *Session) absorbCookies(resp *http.Response) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for _, c := range resp.Cookies() {
		if !isSessionCookie(c.Name) {
			continue
		}
		if c.MaxAge < 0 || c.Value == "" {
			if _, ok := s.cookies[c.Name]; ok {
				delete(s.cookies, c.Name)
				changed = true
			}
			continue
		}
		if s.cookies[c.Name] != c.Value {
			s.cookies[c.Name] = c.Value
			changed = true
		}
	}
	return changed
}

func isSessionCookie(name string) bool {
	for _, n := range SessionCookies {
		if n == name {
			return true
		}
	}
	return false
}

// userIDFromJWT reads the Kleinanzeigen user ID claim from a JWT without
// verifying it; the server verifies tokens, this only names the account.
func userIDFromJWT(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return ""
	}
	var claims map[string]any
	if json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	switch v := claims["https://www.kleinanzeigen.de/user_id"].(type) {
	case float64:
		return strconv.FormatInt(int64(v), 10)
	case string:
		return v
	}
	return ""
}

// ParseCookies reads cookies the way people paste them: a Cookie header
// ("a=b; c=d"), a JSON object, a browser's cookie export (JSON array of
// {name, value}), or a bare refresh_token value.
func ParseCookies(raw string) map[string]string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "Cookie:")
	raw = strings.TrimSpace(raw)
	out := make(map[string]string)
	if raw == "" {
		return out
	}
	if strings.HasPrefix(raw, "{") {
		var m map[string]string
		if json.Unmarshal([]byte(raw), &m) == nil {
			return m
		}
	}
	if strings.HasPrefix(raw, "[") {
		var list []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		if json.Unmarshal([]byte(raw), &list) == nil {
			for _, c := range list {
				out[c.Name] = c.Value
			}
			return out
		}
	}
	if !strings.Contains(raw, "=") {
		out["refresh_token"] = raw
		return out
	}
	for _, part := range strings.Split(raw, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && k != "" {
			out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return out
}
