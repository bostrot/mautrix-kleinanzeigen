package connector

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"

	"maunium.net/go/mautrix/event"

	"github.com/bostrot/mautrix-kleinanzeigen/pkg/kleinanzeigen"
)

func msgAt(id string, minute int, boundness string) *kleinanzeigen.Message {
	return &kleinanzeigen.Message{
		MessageID:    id,
		Type:         kleinanzeigen.MessageTypeText,
		Boundness:    boundness,
		TextShort:    "text " + id,
		ReceivedDate: time.Date(2026, 11, 1, 12, minute, 0, 0, time.UTC).Format(kleinanzeigen.TimeLayout),
	}
}

func ids(msgs []*kleinanzeigen.Message) string {
	var b bytes.Buffer
	for _, m := range msgs {
		b.WriteString(m.MessageID)
	}
	return b.String()
}

func TestBackfillWindow(t *testing.T) {
	msgs := []*kleinanzeigen.Message{msgAt("a", 1, "INBOUND"), msgAt("b", 2, "OUTBOUND"), msgAt("c", 3, "INBOUND"), msgAt("d", 4, "INBOUND")}
	at := func(minute int) time.Time { return time.Date(2026, 11, 1, 12, minute, 0, 0, time.UTC) }
	cases := []struct {
		name     string
		anchorID string
		anchorTS time.Time
		forward  bool
		count    int
		want     string
		more     bool
	}{
		{"forward from nothing", "", time.Time{}, true, 0, "abcd", false},
		{"forward after id", "b", at(2), true, 0, "cd", false},
		{"forward after unknown id by time", "matrix-only", at(2).Add(30 * time.Second), true, 0, "cd", false},
		{"backward latest page", "", time.Time{}, false, 2, "cd", true},
		{"backward before id", "c", at(3), false, 10, "ab", false},
		{"backward before id paged", "d", at(4), false, 2, "bc", true},
		{"forward past the end", "d", at(4), true, 0, "", false},
	}
	for _, tc := range cases {
		got, more := backfillWindow(msgs, tc.anchorID, tc.anchorTS, tc.forward, tc.count)
		if ids(got) != tc.want || more != tc.more {
			t.Errorf("%s: got %q more=%v, want %q more=%v", tc.name, ids(got), more, tc.want, tc.more)
		}
	}
}

func TestFindSent(t *testing.T) {
	sentAt := time.Date(2026, 11, 1, 12, 4, 0, 0, time.UTC)
	conv := &kleinanzeigen.Conversation{Messages: []kleinanzeigen.Message{
		*msgAt("old", 0, "OUTBOUND"),
		*msgAt("x", 4, "OUTBOUND"),
		*msgAt("in", 4, "INBOUND"),
	}}
	conv.Messages[1].TextShort = "Hallo Anna"
	if m := findSent(conv, "1", "Hallo Anna", 0, sentAt); m == nil || m.MessageID != "x" {
		t.Fatalf("got %+v", m)
	}
	// A message older than the send is never taken.
	if m := findSent(conv, "1", "text old", 0, sentAt.Add(time.Hour)); m != nil {
		t.Fatalf("took an old message: %+v", m)
	}
}

func TestSendAllowlist(t *testing.T) {
	cfg := &Config{SendAllowlist: []string{"Anna", "c:onv:1"}}
	if !cfg.mayWrite("x", "7", "anna") || !cfg.mayWrite("c:onv:1", "", "") {
		t.Fatal("allowed conversation refused")
	}
	if cfg.mayWrite("y", "999", "Someone") || cfg.mayWrite("y", "", "") {
		t.Fatal("other conversation allowed")
	}
	if !(&Config{}).mayWrite("y", "999", "Someone") {
		t.Fatal("empty allowlist must allow all")
	}
}

func TestConfigParse(t *testing.T) {
	cfg := &Config{PollInterval: "1s", MaxBackoff: "2s"}
	if err := cfg.parse(); err != nil {
		t.Fatal(err)
	}
	if cfg.pollInterval != 5*time.Second || cfg.maxBackoff != 5*time.Second {
		t.Fatalf("poll %v backoff %v", cfg.pollInterval, cfg.maxBackoff)
	}
	if err := (&Config{PollInterval: "soon"}).parse(); err == nil {
		t.Fatal("bad duration accepted")
	}
}

func TestRoomTopicAndInfoChange(t *testing.T) {
	price := int64(1000)
	conv := &kleinanzeigen.Conversation{AdTitle: "Fahrrad", AdID: "1", AdPriceInEuroCent: &price, AdPriceType: "FIXED", AdStatus: "ACTIVE"}
	if got := roomTopic(conv); got != "Fahrrad · 10 € · https://www.kleinanzeigen.de/s-anzeige/1" {
		t.Fatalf("topic %q", got)
	}
	sold := *conv
	sold.AdStatus = "DELETED"
	if !roomInfoChanged(conv, &sold) || roomInfoChanged(conv, conv) {
		t.Fatal("roomInfoChanged")
	}
}

func TestBridgeable(t *testing.T) {
	if bridgeable(&kleinanzeigen.Message{MessageID: "r", Type: kleinanzeigen.MessageTypeInteractionRating}) {
		t.Fatal("rating prompt bridged")
	}
	if !bridgeable(&kleinanzeigen.Message{MessageID: "p", Type: kleinanzeigen.MessageTypePaymentAndShiping, TextShort: "Anfrage"}) {
		t.Fatal("payment notice dropped")
	}
	if bridgeable(&kleinanzeigen.Message{Type: kleinanzeigen.MessageTypeText, TextShort: "no id"}) {
		t.Fatal("message without ID bridged")
	}
}

func TestToJPEG(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 3))
	img.Set(1, 1, color.NRGBA{R: 255, A: 128})
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	out, err := toJPEG(buf.Bytes(), "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(out, []byte{0xFF, 0xD8, 0xFF}) {
		t.Fatal("not a JPEG")
	}
	if w, h, ok := imageSize(out); !ok || w != 4 || h != 3 {
		t.Fatalf("size %dx%d", w, h)
	}
	if _, err := toJPEG([]byte("nope"), "image/png"); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestCapabilities(t *testing.T) {
	caps := (&KleinanzeigenClient{}).GetCapabilities(context.Background(), nil)
	if caps.File[event.MsgImage] == nil || !caps.ReadReceipts || caps.Edit != 0 || caps.Reply != 0 {
		t.Fatalf("caps %+v", caps)
	}
}
