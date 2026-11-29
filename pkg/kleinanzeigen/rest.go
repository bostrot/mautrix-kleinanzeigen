package kleinanzeigen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var (
	apiBaseURL     = BaseURL
	gatewayBaseURL = GatewayBaseURL
)


// --------------------------------------------------------------------------
// Low-level HTTP helpers
// --------------------------------------------------------------------------

func newHTTPClient() *http.Client {
	return &http.Client{Timeout: 30 * time.Second}
}

// doRequest performs an authenticated request against the Kleinanzeigen API.
// auth may be a Bearer session token OR a raw cookie string (value of the Set-Cookie header).
func doRequest(method, path, auth string, body any, out any) error {
	requestURL := path
	if !strings.HasPrefix(path, "http://") && !strings.HasPrefix(path, "https://") {
		requestURL = apiBaseURL + path
	}

	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal request body: %w", err)
		}
		bodyReader = bytes.NewBuffer(b)
	}

	req, err := http.NewRequest(method, requestURL, bodyReader)
	if err != nil {
		return err
	}

	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "mautrix-kleinanzeigen/0.1.0")
	req.Header.Set("X-ECG-User-Agent", "messagebox-1")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	// Kleinanzeigen accepts both cookie sessions and bearer tokens
	if strings.HasPrefix(auth, "Bearer ") {
		req.Header.Set("Authorization", auth)
	} else if strings.Contains(auth, "=") {
		// raw cookie string like "i=abc; kaz.ssid=xyz"
		req.Header.Set("Cookie", auth)
	} else if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}

	resp, err := newHTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d %s: %s", resp.StatusCode, requestURL, strings.TrimSpace(string(respBody)))
	}

	if out != nil && len(respBody) > 0 {
		return json.Unmarshal(respBody, out)
	}
	return nil
}

func doGet(path, auth string, out any) error {
	return doRequest(http.MethodGet, path, auth, nil, out)
}

func doPost(path, auth string, body any, out any) error {
	return doRequest(http.MethodPost, path, auth, body, out)
}

func doDelete(path, auth string, out any) error {
	return doRequest(http.MethodDelete, path, auth, nil, out)
}

// --------------------------------------------------------------------------
// Auth
// --------------------------------------------------------------------------

// Login authenticates with email + password and returns the user ID and session token.
// NOTE: This endpoint requires Digest Authentication and is currently not working reliably.
// Use LoginWithPlaywright instead.
func Login(email, password string) (userID, token string, err error) {
	body := map[string]string{
		"email":    email,
		"password": password,
	}
	var resp LoginResponse
	if err = doPost("/users/login.json", "", body, &resp); err != nil {
		return
	}
	return resp.UserID, resp.AccessToken, nil
}

// GetSelf returns the authenticated user's profile.
func GetSelf(auth string) (*SelfUser, error) {
	var u SelfUser
	if err := doGet("/users/me.json", auth, &u); err != nil {
		// Keep compatibility with older/newer backend variants.
		if err2 := doGet("/users/me", auth, &u); err2 != nil {
			return nil, err
		}
	}
	return &u, nil
}

// --------------------------------------------------------------------------
// Conversations
// --------------------------------------------------------------------------

// ListConversations returns the paginated inbox for the authenticated user.
// page is 0-based; size is the number of conversations per page.
func ListConversations(auth, userID string, page, size int) (*ConversationListResponse, error) {
	if userID != "" {
		path := fmt.Sprintf("%s/users/%s/conversations?page=%d&size=%d", gatewayBaseURL, url.PathEscape(userID), page, size)
		var resp ConversationListResponse
		if err := doGet(path, auth, &resp); err == nil {
			return &resp, nil
		}
	}

	path := fmt.Sprintf("/users/me/conversations.json?page=%d&size=%d", page, size)
	var legacyResp ConversationListResponse
	if err := doGet(path, auth, &legacyResp); err != nil {
		return nil, err
	}
	return &legacyResp, nil
}

// GetConversation fetches the conversation metadata and the latest messages.
func GetConversation(auth, userID, convID string) (*ConversationDetailResponse, error) {
	if userID != "" {
		path := fmt.Sprintf("%s/users/%s/conversations/%s?contentWarnings=true", gatewayBaseURL, url.PathEscape(userID), url.PathEscape(convID))
		var modern struct {
			Conversation
			Messages []Message `json:"messages"`
		}
		if err := doGet(path, auth, &modern); err == nil {
			return &ConversationDetailResponse{
				Conversation: modern.Conversation,
				Messages:     modern.Messages,
			}, nil
		}
	}

	path := fmt.Sprintf("/users/me/conversations/%s.json", convID)
	var legacyResp ConversationDetailResponse
	if err := doGet(path, auth, &legacyResp); err != nil {
		return nil, err
	}
	return &legacyResp, nil
}

// GetMessages returns messages in a conversation, newest first.
// afterID, if non-empty, returns only messages newer than that ID.
func GetMessages(auth, userID, convID string, limit int, afterID string) ([]Message, error) {
	if userID != "" {
		detail, err := GetConversation(auth, userID, convID)
		if err == nil {
			msgs := detail.Messages
			if afterID != "" {
				filtered := make([]Message, 0, len(msgs))
				for _, msg := range msgs {
					if msg.EffectiveID() == afterID {
						break
					}
					filtered = append(filtered, msg)
				}
				msgs = filtered
			}
			if limit > 0 && len(msgs) > limit {
				msgs = msgs[:limit]
			}
			return msgs, nil
		}
	}

	path := fmt.Sprintf("/users/me/conversations/%s/messages.json?numResults=%d", convID, limit)
	if afterID != "" {
		path += "&afterMessageId=" + afterID
	}
	var envelope struct {
		Messages []Message `json:"messages"`
	}
	if err := doGet(path, auth, &envelope); err != nil {
		return nil, err
	}
	return envelope.Messages, nil
}

// SendMessage posts a text message to a conversation.
// Returns the ID of the newly created message.
func SendMessage(auth, userID, convID, text string) (string, error) {
	body := SendMessageRequest{Message: text}

	if userID != "" {
		path := fmt.Sprintf("%s/users/%s/conversations/%s?warnPhoneNumber=true&warnEmail=true&warnBankDetails=true", gatewayBaseURL, url.PathEscape(userID), url.PathEscape(convID))
		if err := doPost(path, auth, body, nil); err == nil {
			msgs, msgErr := GetMessages(auth, userID, convID, 1, "")
			if msgErr == nil && len(msgs) > 0 {
				return msgs[0].EffectiveID(), nil
			}
			return "", nil
		}
	}

	legacyPath := fmt.Sprintf("/users/me/conversations/%s/messages.json", convID)
	var legacyResp SendMessageResponse
	if err := doPost(legacyPath, auth, body, &legacyResp); err != nil {
		return "", err
	}
	return legacyResp.ID, nil
}

// MarkConversationRead marks all messages in a conversation as read.
func MarkConversationRead(auth, userID, convID string) error {
	if userID != "" {
		path := fmt.Sprintf("%s/users/%s/conversations/read?ids=%s", gatewayBaseURL, url.PathEscape(userID), url.QueryEscape(convID))
		if err := doPost(path, auth, nil, nil); err == nil {
			return nil
		}
	}

	legacyPath := fmt.Sprintf("/users/me/conversations/%s/read.json", convID)
	return doPost(legacyPath, auth, nil, nil)
}
