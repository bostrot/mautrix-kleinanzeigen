package kleinanzeigen

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// TimeLayout is the format of every date the messagebox API returns.
const TimeLayout = "2006-01-02T15:04:05.000-0700"

// ParseTime parses a messagebox date, returning the zero time on failure.
func ParseTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{TimeLayout, "2006-01-02T15:04:05-0700", time.RFC3339Nano} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// Role is the account's side of a conversation.
type Role string

const (
	RoleBuyer  Role = "Buyer"
	RoleSeller Role = "Seller"
)

// Conversation is a messagebox conversation as the list and detail endpoints
// return it. Messages is only filled by the detail endpoint.
type Conversation struct {
	ID                  string    `json:"id"`
	Role                Role      `json:"role"`
	AdID                string    `json:"adId"`
	AdTitle             string    `json:"adTitle"`
	AdStatus            string    `json:"adStatus"`
	AdImage             string    `json:"adImage"`
	AdType              string    `json:"adType"`
	AdPriceInEuroCent   *int64    `json:"adPriceInEuroCent"`
	AdPriceType         string    `json:"adPriceType"`
	BuyerName           string    `json:"buyerName"`
	SellerName          string    `json:"sellerName"`
	UserIDBuyer         int64     `json:"userIdBuyer"`
	UserIDSeller        int64     `json:"userIdSeller"`
	Unread              bool      `json:"unread"`
	UnreadMessagesCount int       `json:"unreadMessagesCount"`
	NumUnread           int       `json:"numUnread"`
	ReceivedDate        string    `json:"receivedDate"`
	TextShortTrimmed    string    `json:"textShortTrimmed"`
	AttachmentsEnabled  bool      `json:"attachmentsEnabled"`
	Messages            []Message `json:"messages"`
}

// LastActivity is when the newest message arrived. The detail endpoint has
// no receivedDate of its own, so the newest message counts there.
func (c *Conversation) LastActivity() time.Time {
	latest := ParseTime(c.ReceivedDate)
	for i := range c.Messages {
		if t := c.Messages[i].Time(); t.After(latest) {
			latest = t
		}
	}
	return latest
}

// Counterpart returns the other person's user ID and name.
func (c *Conversation) Counterpart() (id, name string) {
	if c.Role == RoleBuyer {
		return strconv.FormatInt(c.UserIDSeller, 10), c.SellerName
	}
	return strconv.FormatInt(c.UserIDBuyer, 10), c.BuyerName
}

// Self returns the account's own user ID and name in this conversation.
func (c *Conversation) Self() (id, name string) {
	if c.Role == RoleBuyer {
		return strconv.FormatInt(c.UserIDBuyer, 10), c.BuyerName
	}
	return strconv.FormatInt(c.UserIDSeller, 10), c.SellerName
}

// AdURL is the public page of the conversation's ad.
func (c *Conversation) AdURL() string {
	if c.AdID == "" {
		return ""
	}
	return WebBaseURL + "/s-anzeige/" + c.AdID
}

// AdImageURL returns the ad's picture in a size fit for a room avatar.
func (c *Conversation) AdImageURL() string {
	return strings.ReplaceAll(c.AdImage, "{imageId}", "72")
}

// Price formats the ad price ("12 €", "12 € VB"), or "" when there is none.
func (c *Conversation) Price() string {
	switch c.AdPriceType {
	case "FREE", "GIVE_AWAY":
		return "zu verschenken"
	}
	if c.AdPriceInEuroCent == nil {
		if c.AdPriceType == "NEGOTIABLE" {
			return "VB"
		}
		return ""
	}
	cents := *c.AdPriceInEuroCent
	var price string
	if cents%100 == 0 {
		price = fmt.Sprintf("%d €", cents/100)
	} else {
		price = strings.Replace(fmt.Sprintf("%.2f €", float64(cents)/100), ".", ",", 1)
	}
	if c.AdPriceType == "NEGOTIABLE" {
		price += " VB"
	}
	return price
}

// ConversationList is a page of the inbox.
type ConversationList struct {
	NumUnread     int            `json:"numUnread"`
	LastModified  string         `json:"lastModified"`
	Conversations []Conversation `json:"conversations"`
	Meta          struct {
		NumFound int `json:"numFound"`
		PageSize int `json:"pageSize"`
		PageNum  int `json:"pageNum"`
	} `json:"_meta"`
}

// Message types the messagebox uses.
const (
	MessageTypeText              = "MESSAGE"
	MessageTypePaymentAndShiping = "PAYMENT_AND_SHIPPING_MESSAGE"
	MessageTypeInteractionRating = "INTERACTION_RATING"
	MessageTypeTransactionRating = "TRANSACTION_RATING_REVIEW"
)

// Boundness says who wrote a message, seen from the account.
const (
	Inbound  = "INBOUND"
	Outbound = "OUTBOUND"
)

// Message is one entry in a conversation.
type Message struct {
	MessageID    string       `json:"messageId"`
	Type         string       `json:"type"`
	Boundness    string       `json:"boundness"`
	ReceivedDate string       `json:"receivedDate"`
	TextShort    string       `json:"textShort"`
	Text         string       `json:"text"`
	Title        string       `json:"title"`
	Attachments  []Attachment `json:"attachments"`
	Unichat      *struct {
		AuthorID string `json:"authorId"`
		Payload  struct {
			Type    string `json:"type"`
			Content struct {
				Text string `json:"text"`
			} `json:"content"`
			Fallback struct {
				FallbackText string `json:"fallbackText"`
			} `json:"fallback"`
		} `json:"payload"`
	} `json:"unichatMessage"`
	PaymentAndShippingMessageType string `json:"paymentAndShippingMessageType"`
}

// Time is when the message was sent.
func (m *Message) Time() time.Time {
	return ParseTime(m.ReceivedDate)
}

// Body is the full message text.
func (m *Message) Body() string {
	if m.Unichat != nil {
		if t := m.Unichat.Payload.Content.Text; t != "" {
			return t
		}
		if t := m.Unichat.Payload.Fallback.FallbackText; t != "" {
			return t
		}
	}
	if m.Text != "" && m.Type != MessageTypePaymentAndShiping {
		return m.Text
	}
	return m.TextShort
}

// IsFromMe reports whether the account wrote the message. selfID is the
// account's user ID, used when the API leaves out boundness.
func (m *Message) IsFromMe(selfID string) bool {
	switch m.Boundness {
	case Outbound:
		return true
	case Inbound:
		return false
	}
	return m.Unichat != nil && selfID != "" && m.Unichat.AuthorID == selfID
}

// Attachment is a file on a message. Only pictures exist on the website.
type Attachment struct {
	Title      string `json:"title"`
	URL        string `json:"url"`
	GatewayURL string `json:"gatewayUrl"`
	Format     string `json:"format"`
}
