package kleinanzeigen

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// ErrCaptchaRequired means Auth0 wants a captcha solved, which only a browser
// can do. The browser (cookie) login works instead.
var ErrCaptchaRequired = errors.New("Kleinanzeigen asks for a captcha; use the browser login instead")

// ErrIPBlocked means Kleinanzeigen temporarily refuses logins from the
// bridge's IP range. Signing in in a browser (and handing the bridge the
// session) still works.
var ErrIPBlocked = errors.New("Kleinanzeigen temporarily blocks logins from this server's IP range; use the browser login instead")

// LoginError is a message the login page showed (wrong password and the like).
type LoginError struct{ Message string }

func (e *LoginError) Error() string { return "Kleinanzeigen login failed: " + e.Message }

// PasswordLogin signs in with e-mail and password the way the website's
// login page does, as plain form posts to Auth0's Universal Login. If the
// account has a second step (a code sent by e-mail or an authenticator app),
// Start or SubmitCode returns a Challenge, and SubmitCode continues with the
// code. The result is the session cookies.
type PasswordLogin struct {
	client  *http.Client
	pending *Challenge
}

// Challenge is a second sign-in step that needs a code from the person.
type Challenge struct {
	// Prompt is the page's own explanation, e.g. where the code was sent.
	Prompt string
	url    string
	state  string
}

var (
	stateRe     = regexp.MustCompile(`name="state"\s+value="([^"]+)"`)
	captchaRe   = regexp.MustCompile(`<div[^>]+data-captcha-sitekey`)
	codeInputRe = regexp.MustCompile(`<input[^>]+name="code"`)
	errorRe     = regexp.MustCompile(`(?s)id="error-element-[^"]*"[^>]*>(.*?)</`)
	promptRe    = regexp.MustCompile(`(?s)<p[^>]*>(.*?)</p>`)
	tagRe       = regexp.MustCompile(`<[^>]+>`)
)

// isLoginPage tells Auth0's pages from the website's. A variable so tests
// can serve both from one host.
var isLoginPage = func(u *url.URL) bool {
	login, _ := url.Parse(LoginBaseURL)
	return u.Host == login.Host
}

// NewPasswordLogin prepares a login with its own cookie jar.
func NewPasswordLogin() *PasswordLogin {
	jar, _ := cookiejar.New(nil)
	return &PasswordLogin{client: &http.Client{Jar: jar, Timeout: 60 * time.Second}}
}

type page struct {
	url  *url.URL
	body string
}

func (l *PasswordLogin) do(ctx context.Context, method, target string, form url.Values) (*page, error) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "de-DE,de;q=0.9,en;q=0.8")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", LoginBaseURL)
		req.Header.Set("Referer", target)
	}
	resp, err := l.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	// Kleinanzeigen locks out IP ranges after too many automated logins.
	if resp.StatusCode == http.StatusForbidden && strings.Contains(string(data), "IP-Bereich") {
		return nil, ErrIPBlocked
	}
	// Auth0 answers a wrong password with 400 and the form again.
	if resp.StatusCode >= 500 {
		return nil, &HTTPError{Status: resp.StatusCode, URL: resp.Request.URL.Redacted(), Body: string(data)}
	}
	return &page{url: resp.Request.URL, body: string(data)}, nil
}

func formFields(state string) url.Values {
	return url.Values{
		"state":                       {state},
		"js-available":                {"true"},
		"webauthn-available":          {"false"},
		"is-brave":                    {"false"},
		"webauthn-platform-available": {"false"},
		"action":                      {"default"},
	}
}

// Start submits e-mail and password. It returns the session cookies, or a
// Challenge when a code is needed.
func (l *PasswordLogin) Start(ctx context.Context, email, password string) (map[string]string, *Challenge, error) {
	p, err := l.do(ctx, http.MethodGet, WebBaseURL+"/m-einloggen.html", nil)
	if err != nil {
		return nil, nil, err
	}
	state, err := l.formState(p)
	if err != nil {
		return nil, nil, err
	}
	form := formFields(state)
	form.Set("username", email)
	p, err = l.do(ctx, http.MethodPost, p.url.String(), form)
	if err != nil {
		return nil, nil, err
	}
	if !strings.Contains(p.url.Path, "/password") {
		// Some accounts sign in without a password (passkey or e-mail
		// link); those need the browser.
		if msg := pageError(p.body); msg != "" {
			return nil, nil, &LoginError{Message: msg}
		}
		return l.finish(ctx, p)
	}
	state, err = l.formState(p)
	if err != nil {
		return nil, nil, err
	}
	form = formFields(state)
	form.Set("username", email)
	form.Set("password", password)
	p, err = l.do(ctx, http.MethodPost, p.url.String(), form)
	if err != nil {
		return nil, nil, err
	}
	return l.finish(ctx, p)
}

// SubmitCode continues a login that returned a Challenge.
func (l *PasswordLogin) SubmitCode(ctx context.Context, code string) (map[string]string, *Challenge, error) {
	ch := l.pending
	if ch == nil {
		return nil, nil, errors.New("no login step is waiting for a code")
	}
	form := formFields(ch.state)
	form.Set("code", strings.TrimSpace(code))
	p, err := l.do(ctx, http.MethodPost, ch.url, form)
	if err != nil {
		return nil, nil, err
	}
	return l.finish(ctx, p)
}

func (l *PasswordLogin) formState(p *page) (string, error) {
	if captchaRe.MatchString(p.body) {
		return "", ErrCaptchaRequired
	}
	m := stateRe.FindStringSubmatch(p.body)
	if m == nil {
		return "", fmt.Errorf("unexpected login page at %s", p.url.Redacted())
	}
	return html.UnescapeString(m[1]), nil
}

// finish looks at where a form post ended up: back on the website means
// signed in; a code form means another step; anything else is an error.
func (l *PasswordLogin) finish(ctx context.Context, p *page) (map[string]string, *Challenge, error) {
	web, _ := url.Parse(WebBaseURL)
	if p.url.Host == web.Host && !isLoginPage(p.url) {
		cookies := make(map[string]string)
		for _, c := range l.client.Jar.Cookies(web) {
			if isSessionCookie(c.Name) && c.Value != "" {
				cookies[c.Name] = c.Value
			}
		}
		if cookies["refresh_token"] == "" && cookies["access_token"] == "" {
			return nil, nil, errors.New("login finished without a session cookie")
		}
		return cookies, nil, nil
	}
	if msg := pageError(p.body); msg != "" {
		if captchaRe.MatchString(p.body) {
			return nil, nil, ErrCaptchaRequired
		}
		return nil, nil, &LoginError{Message: msg}
	}
	if captchaRe.MatchString(p.body) {
		return nil, nil, ErrCaptchaRequired
	}
	if codeInputRe.MatchString(p.body) {
		state, err := l.formState(p)
		if err != nil {
			return nil, nil, err
		}
		l.pending = &Challenge{Prompt: pagePrompt(p.body), url: p.url.String(), state: state}
		return nil, l.pending, nil
	}
	return nil, nil, fmt.Errorf("login stopped at an unknown page (%s); use the browser login instead", p.url.Path)
}

func cleanText(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(tagRe.ReplaceAllString(s, " "))), " ")
}

func pageError(body string) string {
	for _, m := range errorRe.FindAllStringSubmatch(body, -1) {
		if t := cleanText(m[1]); t != "" {
			return t
		}
	}
	return ""
}

func pagePrompt(body string) string {
	for _, m := range promptRe.FindAllStringSubmatch(body, -1) {
		if t := cleanText(m[1]); t != "" {
			return t
		}
	}
	return "Enter the code Kleinanzeigen sent you."
}
