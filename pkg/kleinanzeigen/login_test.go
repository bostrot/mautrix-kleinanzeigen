package kleinanzeigen

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// fakeAuth0 imitates the website login redirect and Auth0's identifier,
// password and e-mail code pages.
func fakeAuth0(t *testing.T, withCode, withCaptcha bool) {
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	WebBaseURL, LoginBaseURL = srv.URL, srv.URL
	t.Cleanup(func() {
		WebBaseURL, LoginBaseURL = "https://www.kleinanzeigen.de", "https://login.kleinanzeigen.de"
	})
	// The test server is one host, so "back on the website" is told apart
	// by path; finish() compares hosts, which match here. Keep the login
	// pages under /u/ and only let the callback set cookies.
	form := func(w http.ResponseWriter, kind, extra string) {
		captcha := ""
		if withCaptcha {
			captcha = `<div class="ulp-captcha" data-captcha-sitekey="x" data-captcha-provider="auth0_v2"></div>`
		}
		fmt.Fprintf(w, `<form class="_form-%s" method="POST"><input type="hidden" name="state" value="st-%s"/>%s%s</form>`, kind, kind, captcha, extra)
	}
	mux.HandleFunc("/m-einloggen.html", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/u/login/identifier?state=st-id", http.StatusFound)
	})
	mux.HandleFunc("/u/login/identifier", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			form(w, "id", `<input name="username"/>`)
			return
		}
		_ = r.ParseForm()
		if r.Form.Get("state") != "st-id" || r.Form.Get("username") != "a@example.com" {
			t.Errorf("identifier form %v", r.Form)
		}
		http.Redirect(w, r, "/u/login/password?state=st-pw", http.StatusFound)
	})
	mux.HandleFunc("/u/login/password", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			form(w, "pw", `<input name="password"/>`)
			return
		}
		_ = r.ParseForm()
		if r.Form.Get("password") != "secret" {
			w.WriteHeader(http.StatusBadRequest)
			form(w, "pw", `<span id="error-element-password" class="ulp-input-error">Falsche E-Mail-Adresse oder falsches Passwort</span>`)
			return
		}
		if withCode {
			http.Redirect(w, r, "/u/mfa-email-challenge?state=st-code", http.StatusFound)
			return
		}
		http.Redirect(w, r, "/callback", http.StatusFound)
	})
	mux.HandleFunc("/u/mfa-email-challenge", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			fmt.Fprint(w, `<p>Wir haben einen Code an a***@example.com gesendet.</p>`)
			form(w, "code", `<input type="text" name="code"/>`)
			return
		}
		_ = r.ParseForm()
		if r.Form.Get("code") != "123456" || r.Form.Get("state") != "st-code" {
			form(w, "code", `<input type="text" name="code"/><span id="error-element-code">Code ungültig</span>`)
			return
		}
		http.Redirect(w, r, "/callback", http.StatusFound)
	})
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "access_token", Value: "acc", Path: "/"})
		http.SetCookie(w, &http.Cookie{Name: "refresh_token", Value: "ref", Path: "/"})
		http.Redirect(w, r, "/m-meins.html", http.StatusFound)
	})
	mux.HandleFunc("/m-meins.html", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html>Mein Kleinanzeigen</html>")
	})
}

// The fake serves login and website from one host; mark the login pages as
// a different host by rewriting LoginBaseURL checks via the path prefix.
func init() {
	isLoginPage = func(u *url.URL) bool { return strings.HasPrefix(u.Path, "/u/") }
}

func TestPasswordLogin(t *testing.T) {
	fakeAuth0(t, false, false)
	cookies, ch, err := NewPasswordLogin().Start(context.Background(), "a@example.com", "secret")
	if err != nil || ch != nil {
		t.Fatalf("err=%v challenge=%v", err, ch)
	}
	if cookies["refresh_token"] != "ref" || cookies["access_token"] != "acc" {
		t.Fatalf("cookies %v", cookies)
	}
}

func TestPasswordLoginWrongPassword(t *testing.T) {
	fakeAuth0(t, false, false)
	_, _, err := NewPasswordLogin().Start(context.Background(), "a@example.com", "nope")
	var le *LoginError
	if !errors.As(err, &le) || !strings.Contains(le.Message, "falsches Passwort") {
		t.Fatalf("err = %v", err)
	}
}

func TestPasswordLoginWithCode(t *testing.T) {
	fakeAuth0(t, true, false)
	l := NewPasswordLogin()
	_, ch, err := l.Start(context.Background(), "a@example.com", "secret")
	if err != nil || ch == nil {
		t.Fatalf("err=%v challenge=%v", err, ch)
	}
	if !strings.Contains(ch.Prompt, "Code") {
		t.Fatalf("prompt %q", ch.Prompt)
	}
	cookies, ch, err := l.SubmitCode(context.Background(), " 123456 ")
	if err != nil || ch != nil || cookies["refresh_token"] != "ref" {
		t.Fatalf("cookies=%v challenge=%v err=%v", cookies, ch, err)
	}
}

func TestPasswordLoginCaptcha(t *testing.T) {
	fakeAuth0(t, false, true)
	_, _, err := NewPasswordLogin().Start(context.Background(), "a@example.com", "secret")
	if !errors.Is(err, ErrCaptchaRequired) {
		t.Fatalf("err = %v", err)
	}
}
