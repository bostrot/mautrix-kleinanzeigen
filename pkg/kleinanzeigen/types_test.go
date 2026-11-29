package kleinanzeigen

import (
	"encoding/json"
	"testing"
	"time"
)

// A conversation shaped like the messagebox returns it, with made-up content.
const sampleConversation = `{
  "id": "1a:2b:3c",
  "role": "Seller",
  "buyerName": "Käufer",
  "sellerName": "Verkäufer",
  "userIdBuyer": 111,
  "userIdSeller": 222,
  "adId": "3000000001",
  "adTitle": "Fahrrad",
  "adStatus": "ACTIVE",
  "adImage": "https://img.kleinanzeigen.de/api/v1/prod-ads/images/aa/abc?rule=$_{imageId}.JPG",
  "adPriceInEuroCent": 1250,
  "adPriceType": "NEGOTIABLE",
  "receivedDate": "2026-11-02T18:19:48.783+0100",
  "messages": [
    {"messageId": "m1", "type": "MESSAGE", "boundness": "INBOUND", "receivedDate": "2026-10-11T16:44:00.881+0200",
     "textShort": "Noch da?", "attachments": [],
     "unichatMessage": {"authorId": "111", "payload": {"type": "chat/text-message", "content": {"text": "Noch da? Ganzer Text"}}}},
    {"messageId": "m2", "type": "MESSAGE", "boundness": "OUTBOUND", "receivedDate": "2026-10-11T17:00:00.000+0200",
     "textShort": "", "attachments": [{"title": "x.jpg", "gatewayUrl": "https://gateway.kleinanzeigen.de/messagebox/api/users/222/conversation-attachments?messageId=m2&filename=x.jpg", "format": "image/jpeg"}]},
    {"messageId": "m3", "type": "PAYMENT_AND_SHIPPING_MESSAGE", "receivedDate": "2026-10-12T10:00:00.000+0200",
     "title": "Anfrage erhalten", "textShort": "Anfrage erhalten", "text": "<b>Details</b>"},
    {"messageId": "m4", "type": "INTERACTION_RATING", "boundness": "INBOUND", "receivedDate": "2026-11-14T06:18:08.981+0100"}
  ]
}`

func TestConversationParsing(t *testing.T) {
	var c Conversation
	if err := json.Unmarshal([]byte(sampleConversation), &c); err != nil {
		t.Fatal(err)
	}
	if id, name := c.Counterpart(); id != "111" || name != "Käufer" {
		t.Fatalf("counterpart %s %s", id, name)
	}
	if id, _ := c.Self(); id != "222" {
		t.Fatalf("self %s", id)
	}
	if got := c.Price(); got != "12,50 € VB" {
		t.Fatalf("price %q", got)
	}
	if got := c.AdImageURL(); got != "https://img.kleinanzeigen.de/api/v1/prod-ads/images/aa/abc?rule=$_72.JPG" {
		t.Fatalf("image %q", got)
	}
	if got := c.AdURL(); got != "https://www.kleinanzeigen.de/s-anzeige/3000000001" {
		t.Fatalf("ad url %q", got)
	}
	want := time.Date(2026, 11, 14, 5, 18, 8, 981e6, time.UTC)
	if !c.LastActivity().Equal(want) {
		t.Fatalf("activity %v", c.LastActivity())
	}
	m := c.Messages
	if m[0].Body() != "Noch da? Ganzer Text" || m[0].IsFromMe("222") {
		t.Fatalf("m1 %q from me %v", m[0].Body(), m[0].IsFromMe("222"))
	}
	if !m[1].IsFromMe("222") || len(m[1].Attachments) != 1 {
		t.Fatal("m2")
	}
	if m[2].Body() != "Anfrage erhalten" {
		t.Fatalf("m3 %q", m[2].Body())
	}
}

func TestPriceFormats(t *testing.T) {
	cents := func(v int64) *int64 { return &v }
	cases := []struct {
		c    Conversation
		want string
	}{
		{Conversation{AdPriceInEuroCent: cents(1200), AdPriceType: "FIXED"}, "12 €"},
		{Conversation{AdPriceType: "NEGOTIABLE"}, "VB"},
		{Conversation{AdPriceType: "FREE"}, "zu verschenken"},
		{Conversation{}, ""},
	}
	for _, tc := range cases {
		if got := tc.c.Price(); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.c, got, tc.want)
		}
	}
}
