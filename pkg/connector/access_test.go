package connector

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLoginCheck(t *testing.T) {
	invited := "@a:example.org"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["network"] != "kleinanzeigen" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]bool{"allowed": body["matrix_user_id"] == invited})
	}))
	defer srv.Close()
	ctx := context.Background()

	// Off: everyone may sign in.
	for _, c := range []*LoginCheck{nil, {}, {URL: "  "}} {
		if err := c.mayLogIn(ctx, "@b:example.org"); err != nil {
			t.Fatalf("check off: %v", err)
		}
	}

	on := &LoginCheck{URL: srv.URL, Token: "secret"}
	if err := on.mayLogIn(ctx, "@a:example.org"); err != nil {
		t.Fatalf("invited: %v", err)
	}
	if err := on.mayLogIn(ctx, "@b:example.org"); !errors.Is(err, ErrNotInvited) {
		t.Fatalf("not invited: %v", err)
	}

	// A wrong token, or no service at all, refuses rather than opens.
	wrong := &LoginCheck{URL: srv.URL, Token: "nope"}
	if err := wrong.mayLogIn(ctx, "@a:example.org"); !errors.Is(err, ErrCheckFailed) {
		t.Fatalf("wrong token: %v", err)
	}
	down := &LoginCheck{URL: "http://127.0.0.1:1/allowed"}
	if err := down.mayLogIn(ctx, "@a:example.org"); !errors.Is(err, ErrCheckFailed) {
		t.Fatalf("down: %v", err)
	}
}
