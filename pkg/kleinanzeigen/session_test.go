package kleinanzeigen

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fakeJWT(userID int64) string {
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"alg":"none"}`))
	claims, _ := json.Marshal(map[string]any{"https://www.kleinanzeigen.de/user_id": userID})
	return header + "." + enc.EncodeToString(claims) + ".sig"
}

// fakeSite serves the website token endpoint and the messagebox gateway.
type fakeSite struct {
	*httptest.Server
	tokenCalls atomic.Int32
	rotate     bool
	gatewayHit func(w http.ResponseWriter, r *http.Request)
}

func newFakeSite(t *testing.T) *fakeSite {
	f := &fakeSite{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/m-access-token.json":
			f.tokenCalls.Add(1)
			c, err := r.Cookie("refresh_token")
			if err != nil || c.Value != "good" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if f.rotate {
				http.SetCookie(w, &http.Cookie{Name: "access_token", Value: "fresh-access", MaxAge: 86400})
				http.SetCookie(w, &http.Cookie{Name: "tracking", Value: "ignored"})
			}
			w.Header().Set("Authorization", "Bearer "+fakeJWT(42))
			fmt.Fprintf(w, `{"expiration": %d}`, time.Now().Add(time.Hour).UnixMilli())
		case strings.HasPrefix(r.URL.Path, "/messagebox/"):
			if r.Header.Get("Authorization") != "Bearer "+fakeJWT(42) || r.Header.Get("X-ECG-USER-AGENT") != "messagebox-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			f.gatewayHit(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	WebBaseURL, GatewayBaseURL = f.URL, f.URL
	t.Cleanup(func() {
		WebBaseURL, GatewayBaseURL = "https://www.kleinanzeigen.de", "https://gateway.kleinanzeigen.de"
	})
	return f
}

func TestTokenIsCachedAndUserIDRead(t *testing.T) {
	f := newFakeSite(t)
	s := NewSession(map[string]string{"refresh_token": "good"})
	for range 3 {
		tok, err := s.Token(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(tok, "Bearer ") {
			t.Fatalf("token %q", tok)
		}
	}
	if n := f.tokenCalls.Load(); n != 1 {
		t.Fatalf("token fetched %d times, want 1", n)
	}
	if s.UserID() != "42" {
		t.Fatalf("user ID %q", s.UserID())
	}
}

func TestRotatedCookiesArePersisted(t *testing.T) {
	f := newFakeSite(t)
	f.rotate = true
	s := NewSession(map[string]string{"refresh_token": "good", "access_token": "old", "junk": "x"})
	var saved map[string]string
	s.OnCookiesChanged = func(c map[string]string) { saved = c }
	if _, err := s.Token(context.Background()); err != nil {
		t.Fatal(err)
	}
	if saved["access_token"] != "fresh-access" || saved["refresh_token"] != "good" {
		t.Fatalf("saved %v", saved)
	}
	if _, ok := saved["tracking"]; ok {
		t.Fatal("non-session cookie kept")
	}
	if _, ok := saved["junk"]; ok {
		t.Fatal("unknown pasted cookie kept")
	}
}

func TestExpiredSessionIsLoggedOut(t *testing.T) {
	newFakeSite(t)
	s := NewSession(map[string]string{"refresh_token": "revoked"})
	if _, err := s.Token(context.Background()); !errors.Is(err, ErrLoggedOut) {
		t.Fatalf("err = %v, want ErrLoggedOut", err)
	}
	if _, err := NewSession(nil).Token(context.Background()); !errors.Is(err, ErrLoggedOut) {
		t.Fatalf("empty session: err = %v", err)
	}
}

func TestGatewayRetriesOnceAfter401(t *testing.T) {
	f := newFakeSite(t)
	var calls atomic.Int32
	f.gatewayHit = func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"conversations":[{"id":"c1","role":"Seller","buyerName":"Anna","userIdBuyer":7,"userIdSeller":42}]}`)
	}
	s := NewSession(map[string]string{"refresh_token": "good"})
	list, err := s.ListConversations(context.Background(), 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Conversations) != 1 || calls.Load() != 2 || f.tokenCalls.Load() != 2 {
		t.Fatalf("convs=%d gateway=%d token=%d", len(list.Conversations), calls.Load(), f.tokenCalls.Load())
	}
	if id, name := list.Conversations[0].Counterpart(); id != "7" || name != "Anna" {
		t.Fatalf("counterpart %s %s", id, name)
	}
}

func TestSendMessageText(t *testing.T) {
	f := newFakeSite(t)
	var got map[string]string
	var query string
	f.gatewayHit = func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/messagebox/api/users/42/conversations/a:b:c" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		query = r.URL.RawQuery
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusCreated)
	}
	s := NewSession(map[string]string{"refresh_token": "good"})
	if err := s.SendMessage(context.Background(), "a:b:c", "Hallo", nil); err != nil {
		t.Fatal(err)
	}
	if got["message"] != "Hallo" {
		t.Fatalf("body %v", got)
	}
	if !strings.Contains(query, "warnPhoneNumber=false") {
		t.Fatalf("query %q", query)
	}
}

func TestSendMessageWithPicture(t *testing.T) {
	f := newFakeSite(t)
	f.gatewayHit = func(w http.ResponseWriter, r *http.Request) {
		mr, err := r.MultipartReader()
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			names = append(names, p.FormName())
			data, _ := io.ReadAll(p)
			if p.FormName() == "message" && string(data) != `{"message":"Bild"}` {
				t.Errorf("message part %s", data)
			}
			if p.FormName() == "attachment" && (string(data) != "JPEG" || p.Header.Get("Content-Type") != "image/jpeg") {
				t.Errorf("attachment part %q %v", data, p.Header)
			}
		}
		if strings.Join(names, ",") != "attachment,message" {
			t.Errorf("parts %v", names)
		}
	}
	s := NewSession(map[string]string{"refresh_token": "good"})
	err := s.SendMessage(context.Background(), "c", "Bild", []OutgoingFile{{Name: "a.jpg", MimeType: "image/jpeg", Data: []byte("JPEG")}})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDownloadAttachmentOnlyFromGateway(t *testing.T) {
	newFakeSite(t)
	s := NewSession(map[string]string{"refresh_token": "good"})
	_, _, err := s.DownloadAttachment(context.Background(), &Attachment{GatewayURL: "https://evil.example/x"})
	if err == nil {
		t.Fatal("fetched an attachment from a foreign host with the token")
	}
}

func TestParseCookies(t *testing.T) {
	cases := map[string]map[string]string{
		"refresh_token=abc; access_token=ey.x.y":   {"refresh_token": "abc", "access_token": "ey.x.y"},
		"Cookie: refresh_token=abc":                {"refresh_token": "abc"},
		`{"refresh_token":"abc"}`:                  {"refresh_token": "abc"},
		`[{"name":"refresh_token","value":"abc"}]`: {"refresh_token": "abc"},
		"  JV_abc  ": {"refresh_token": "JV_abc"},
	}
	for in, want := range cases {
		got := ParseCookies(in)
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%q: %s = %q, want %q", in, k, got[k], v)
			}
		}
	}
}
