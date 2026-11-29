package kleinanzeigen

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
)

// maxAttachmentSize caps downloads of message pictures.
const maxAttachmentSize = 50 << 20

// gatewayRequest sends an authenticated request to the gateway. A 401 drops
// the cached token and retries once with a fresh one.
func (s *Session) gatewayRequest(ctx context.Context, method, rawURL string, body func() (io.Reader, string), accept string) (*http.Response, error) {
	if !strings.HasPrefix(rawURL, "http") {
		rawURL = GatewayBaseURL + rawURL
	}
	for attempt := 0; ; attempt++ {
		token, err := s.Token(ctx)
		if err != nil {
			return nil, err
		}
		var reader io.Reader
		var contentType string
		if body != nil {
			reader, contentType = body()
		}
		req, err := http.NewRequestWithContext(ctx, method, rawURL, reader)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", token)
		req.Header.Set("X-ECG-USER-AGENT", "messagebox-1")
		req.Header.Set("User-Agent", UserAgent)
		req.Header.Set("Origin", WebBaseURL)
		req.Header.Set("Referer", WebBaseURL+"/")
		req.Header.Set("Accept", accept)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := s.HTTP.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			resp.Body.Close()
			s.InvalidateToken()
			continue
		}
		if resp.StatusCode >= 300 {
			data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			return nil, &HTTPError{Status: resp.StatusCode, URL: req.URL.Redacted(), Body: string(data)}
		}
		return resp, nil
	}
}

func (s *Session) gatewayJSON(ctx context.Context, method, path string, body func() (io.Reader, string), out any) error {
	resp, err := s.gatewayRequest(ctx, method, path, body, "application/json")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

func (s *Session) userPath() (string, error) {
	uid := s.UserID()
	if uid == "" {
		return "", errors.New("user ID unknown: no token fetched yet")
	}
	return "/messagebox/api/users/" + url.PathEscape(uid), nil
}

// ListConversations returns one page (0-based) of the inbox, newest first.
func (s *Session) ListConversations(ctx context.Context, page, size int) (*ConversationList, error) {
	if _, err := s.Token(ctx); err != nil {
		return nil, err
	}
	base, err := s.userPath()
	if err != nil {
		return nil, err
	}
	var out ConversationList
	err = s.gatewayJSON(ctx, http.MethodGet, fmt.Sprintf("%s/conversations?page=%d&size=%d", base, page, size), nil, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// GetConversation returns a conversation with all of its messages, oldest
// first.
func (s *Session) GetConversation(ctx context.Context, convID string) (*Conversation, error) {
	if _, err := s.Token(ctx); err != nil {
		return nil, err
	}
	base, err := s.userPath()
	if err != nil {
		return nil, err
	}
	var out Conversation
	err = s.gatewayJSON(ctx, http.MethodGet, base+"/conversations/"+url.PathEscape(convID)+"?contentWarnings=true", nil, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// OutgoingFile is a picture to send.
type OutgoingFile struct {
	Name     string
	MimeType string
	Data     []byte
}

// SendMessage posts text and/or pictures to a conversation. Kleinanzeigen's
// own warnings about phone numbers, e-mail addresses and bank details in a
// message are turned off: the website asks before sending such a message, and
// a bridged message has no one to ask, so it is sent as written.
func (s *Session) SendMessage(ctx context.Context, convID, text string, files []OutgoingFile) error {
	if _, err := s.Token(ctx); err != nil {
		return err
	}
	base, err := s.userPath()
	if err != nil {
		return err
	}
	path := base + "/conversations/" + url.PathEscape(convID) + "?warnPhoneNumber=false&warnEmail=false&warnBankDetails=false"
	payload, _ := json.Marshal(map[string]string{"message": text})
	var body func() (io.Reader, string)
	if len(files) == 0 {
		body = func() (io.Reader, string) {
			return bytes.NewReader(payload), "application/json"
		}
	} else {
		body = func() (io.Reader, string) {
			var buf bytes.Buffer
			w := multipart.NewWriter(&buf)
			for _, f := range files {
				h := make(textproto.MIMEHeader)
				h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="attachment"; filename=%q`, f.Name))
				h.Set("Content-Type", f.MimeType)
				part, _ := w.CreatePart(h)
				_, _ = part.Write(f.Data)
			}
			h := make(textproto.MIMEHeader)
			h.Set("Content-Disposition", `form-data; name="message"; filename="blob"`)
			h.Set("Content-Type", "application/json")
			part, _ := w.CreatePart(h)
			_, _ = part.Write(payload)
			_ = w.Close()
			return &buf, w.FormDataContentType()
		}
	}
	return s.gatewayJSON(ctx, http.MethodPost, path, body, nil)
}

// MarkRead marks every message in a conversation as read.
func (s *Session) MarkRead(ctx context.Context, convID string) error {
	if _, err := s.Token(ctx); err != nil {
		return err
	}
	base, err := s.userPath()
	if err != nil {
		return err
	}
	return s.gatewayJSON(ctx, http.MethodPost, base+"/conversations/read?ids="+url.QueryEscape(convID), nil, nil)
}

// DownloadAttachment fetches a message picture.
func (s *Session) DownloadAttachment(ctx context.Context, att *Attachment) ([]byte, string, error) {
	target := att.GatewayURL
	if target == "" {
		target = strings.Replace(att.URL, "https://api.kleinanzeigen.de/api/", GatewayBaseURL+"/messagebox/api/", 1)
	}
	// The bearer token goes with the request, so only to the gateway.
	if !strings.HasPrefix(target, GatewayBaseURL+"/") {
		return nil, "", fmt.Errorf("refusing to fetch attachment from %q", target)
	}
	resp, err := s.gatewayRequest(ctx, http.MethodGet, target, nil, "image/webp,image/*,*/*")
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAttachmentSize))
	if err != nil {
		return nil, "", err
	}
	mime := resp.Header.Get("Content-Type")
	if mime == "" || mime == "application/octet-stream" {
		mime = att.Format
	}
	return data, mime, nil
}

// FetchPublic downloads a public file (an ad picture) without credentials.
func (s *Session) FetchPublic(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, &HTTPError{Status: resp.StatusCode, URL: rawURL}
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxAttachmentSize))
}
