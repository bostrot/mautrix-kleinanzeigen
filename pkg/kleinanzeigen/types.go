// Package kleinanzeigen provides Go types and HTTP helpers for the Kleinanzeigen REST API.
package kleinanzeigen

import (
	"strconv"
	"time"
)

const (
	// BaseURL is the Kleinanzeigen API base.
	BaseURL = "https://api.kleinanzeigen.de/api"
	// GatewayBaseURL is the modern gateway endpoint used by the web app.
	GatewayBaseURL = "https://gateway.kleinanzeigen.de/messagebox/api"

	// WebBaseURL is the Kleinanzeigen web base used for media and web endpoints.
	WebBaseURL = "https://www.kleinanzeigen.de"
)

// --------------------------------------------------------------------------
// Auth / Self
// --------------------------------------------------------------------------

// LoginResponse is returned by the /users/login.json endpoint.
type LoginResponse struct {
	UserID      string `json:"userId"`
	AccessToken string `json:"sessionToken"`
}

// SelfUser is the minimal profile returned by /users/me.json.
type SelfUser struct {
	ID          string `json:"id"`
	UserName    string `json:"userName"`
	DisplayName string `json:"displayName"`
	Email       string `json:"email"`
	AvatarURL   string `json:"pictureURL"`
}

// --------------------------------------------------------------------------
// Conversations
// --------------------------------------------------------------------------

// ConversationListResponse is the envelope around a list of conversations.
type ConversationListResponse struct {
	Conversations    []Conversation `json:"conversations"`
	NumConversations int            `json:"numConversations"`
}

// Conversation represents a single messaging thread.
type Conversation struct {
	ID                  string    `json:"id"`
	AdID                string    `json:"adId"`
	AdTitle             string    `json:"adTitle"`
	AdImageURL          string    `json:"adImageURL"`
	AdImage             string    `json:"adImage"`
	AdPriceString       string    `json:"adPrice"`
	UnreadMessages      int       `json:"unreadMessages"`
	UnreadMessagesCount int       `json:"unreadMessagesCount"`
	LastMessage         *Message  `json:"lastMessage,omitempty"`
	OtherParty          *ConvUser `json:"otherParty,omitempty"`
	CreationDate        KZTime    `json:"creationDate"`
	ReceivedDate        KZTime    `json:"receivedDate"`
	Active              bool      `json:"active"`

	Role         string `json:"role"`
	BuyerName    string `json:"buyerName"`
	SellerName   string `json:"sellerName"`
	UserIDBuyer  int64  `json:"userIdBuyer"`
	UserIDSeller int64  `json:"userIdSeller"`
}

// ConvUser is the remote party in a conversation.
type ConvUser struct {
	ID          string `json:"id"`
	AccountName string `json:"accountName"`
	AvatarURL   string `json:"pictureURL"`
}

// ImageURL returns whichever ad image URL is present in the response variant.
func (c *Conversation) ImageURL() string {
	if c.AdImageURL != "" {
		return c.AdImageURL
	}
	return c.AdImage
}

// Counterparty derives the other conversation participant from buyer/seller fields.
func (c *Conversation) Counterparty(selfUserID string) *ConvUser {
	if c.OtherParty != nil {
		return c.OtherParty
	}
	if selfUserID == "" {
		return nil
	}

	buyerID := strconv.FormatInt(c.UserIDBuyer, 10)
	sellerID := strconv.FormatInt(c.UserIDSeller, 10)
	if selfUserID == buyerID && sellerID != "0" {
		return &ConvUser{ID: sellerID, AccountName: c.SellerName}
	}
	if selfUserID == sellerID && buyerID != "0" {
		return &ConvUser{ID: buyerID, AccountName: c.BuyerName}
	}
	return nil
}

// ConversationDetailResponse is the response from a single-conversation fetch.
type ConversationDetailResponse struct {
	Conversation Conversation `json:"conversation"`
	Messages     []Message    `json:"messages"`
}

// --------------------------------------------------------------------------
// Messages
// --------------------------------------------------------------------------

// Message represents a single chat message.
type Message struct {
	ID             string `json:"id"`
	MessageID      string `json:"messageId"`
	ConversationID string `json:"conversationId"`
	SenderID       string `json:"senderId"`
	ReceiverID     string `json:"receiverId"`
	Text           string `json:"textShort"` // plain-text body
	TextLong       string `json:"textLong"`
	MessageType    string `json:"messageType"` // "TEXT", "IMAGE", "BID", ...
	Type           string `json:"type"`        // modern schema: "MESSAGE", ...
	Boundness      string `json:"boundness"`   // modern schema: "INBOUND" / "OUTBOUND"
	Title          string `json:"title"`
	Status         string `json:"messageStatus"` // "SENT", "READ"
	CreationDate   KZTime `json:"creationDate"`
	ReceivedDate   KZTime `json:"receivedDate"`
	ImageURL       string `json:"imageURL"`
}

// EffectiveID returns the canonical message ID across response variants.
func (m *Message) EffectiveID() string {
	if m.ID != "" {
		return m.ID
	}
	return m.MessageID
}

// EffectiveType returns the canonical message type across response variants.
func (m *Message) EffectiveType() string {
	if m.MessageType != "" {
		return m.MessageType
	}
	if m.Type != "" {
		return m.Type
	}
	return "TEXT"
}

// EffectiveText returns the best available message body.
func (m *Message) EffectiveText() string {
	if m.TextLong != "" {
		return m.TextLong
	}
	return m.Text
}

// IsFromMe returns true when the message was sent by userID.
func (m *Message) IsFromMe(userID string) bool {
	if m.Boundness != "" {
		return m.Boundness == "OUTBOUND"
	}
	return m.SenderID == userID
}

// Timestamp returns the message creation time.
func (m *Message) Timestamp() time.Time {
	t := time.Time(m.CreationDate)
	if !t.IsZero() {
		return t
	}
	return time.Time(m.ReceivedDate)

}

// SendMessageRequest is the body sent to the send-message endpoint.
type SendMessageRequest struct {
	Message string `json:"message"`
}

// SendMessageResponse is the response from the send-message endpoint.
type SendMessageResponse struct {
	ID string `json:"id"`
}

// --------------------------------------------------------------------------
// Helpers
// --------------------------------------------------------------------------

// KZTime is a time.Time that unmarshals from Kleinanzeigen's ISO-8601 strings.
type KZTime time.Time

func (t *KZTime) UnmarshalJSON(data []byte) error {
	s := string(data)
	if s == "null" || s == `""` || len(s) < 2 {
		return nil
	}
	// Strip surrounding quotes
	s = s[1 : len(s)-1]
	// Try RFC3339 first, then a few common variants
	for _, layout := range []string{time.RFC3339, time.RFC3339Nano, "2006-01-02T15:04:05-0700"} {
		if parsed, err := time.Parse(layout, s); err == nil {
			*t = KZTime(parsed)
			return nil
		}
	}
	return nil
}

func (t KZTime) MarshalJSON() ([]byte, error) {
	return []byte(`"` + time.Time(t).Format(time.RFC3339) + `"`), nil
}
