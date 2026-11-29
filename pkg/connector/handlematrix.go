package connector

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"strings"
	"time"

	_ "golang.org/x/image/webp"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/event"

	"github.com/bostrot/mautrix-kleinanzeigen/pkg/kleinanzeigen"
)

// maxTextLength is a conservative cap; the website allows long messages but
// does not document a limit.
const maxTextLength = 4000

var imageFeatures = &event.FileFeatures{
	MimeTypes: map[string]event.CapabilitySupportLevel{
		"image/jpeg": event.CapLevelFullySupported,
		// Converted to JPEG, as the website does.
		"image/png":  event.CapLevelPartialSupport,
		"image/gif":  event.CapLevelPartialSupport,
		"image/webp": event.CapLevelPartialSupport,
	},
	Caption:          event.CapLevelFullySupported,
	MaxCaptionLength: maxTextLength,
	MaxSize:          20 << 20,
}

// GetCapabilities: plain text and pictures, no edits, replies, reactions or
// deletes (the website has none of these).
func (c *KleinanzeigenClient) GetCapabilities(_ context.Context, _ *bridgev2.Portal) *event.RoomFeatures {
	return &event.RoomFeatures{
		ID:            "de.kleinanzeigen.capabilities.2026_11",
		MaxTextLength: maxTextLength,
		File: event.FileFeatureMap{
			event.MsgImage: imageFeatures,
		},
		ReadReceipts: true,
	}
}

// errNotAllowed refuses writes outside the send allowlist.
var errNotAllowed = errors.New("sending to this conversation is turned off in the bridge config (network.send_allowlist)")

func (c *KleinanzeigenClient) mayWrite(convID string) bool {
	c.mu.Lock()
	conv := c.convs[convID]
	c.mu.Unlock()
	var otherID, otherName string
	if conv != nil {
		otherID, otherName = conv.Counterpart()
	}
	return c.config().mayWrite(convID, otherID, otherName)
}

// HandleMatrixMessage sends a Matrix message to Kleinanzeigen.
func (c *KleinanzeigenClient) HandleMatrixMessage(ctx context.Context, msg *bridgev2.MatrixMessage) (*bridgev2.MatrixMessageResponse, error) {
	convID := string(msg.Portal.ID)
	if !c.mayWrite(convID) {
		return nil, bridgev2.WrapErrorInStatus(errNotAllowed).WithIsCertain(true).WithSendNotice(true)
	}
	content := msg.Content
	var text string
	var files []kleinanzeigen.OutgoingFile
	switch content.MsgType {
	case event.MsgText, event.MsgNotice:
		text = content.Body
	case event.MsgEmote:
		text = "* " + content.Body
	case event.MsgImage:
		file, err := c.outgoingImage(ctx, content)
		if err != nil {
			return nil, err
		}
		files = append(files, *file)
		if content.FileName != "" && content.Body != content.FileName {
			text = content.Body
		}
	default:
		return nil, bridgev2.ErrUnsupportedMessageType
	}
	text = strings.TrimSpace(text)
	if text == "" && len(files) == 0 {
		return nil, errors.New("empty message")
	}

	lock := c.convLock(convID)
	lock.Lock()
	defer lock.Unlock()
	sentAt := time.Now()
	if err := c.session.SendMessage(ctx, convID, text, files); err != nil {
		return nil, err
	}
	// The send response has no message ID; the newest own message has it.
	detail, err := c.session.GetConversation(ctx, convID)
	if err != nil {
		return nil, fmt.Errorf("message sent, but reading it back failed: %w", err)
	}
	c.rememberDetail(detail)
	sent := findSent(detail, c.selfID(), text, len(files), sentAt)
	if sent == nil {
		return nil, errors.New("message sent, but it did not show up in the conversation")
	}
	resp := &bridgev2.MatrixMessageResponse{
		DB: &database.Message{
			ID:        networkid.MessageID(sent.MessageID),
			SenderID:  networkid.UserID(c.selfID()),
			Timestamp: sent.Time(),
		},
	}
	if len(files) > 0 && len(sent.Attachments) > 0 {
		// The picture is the message's first attachment part.
		resp.DB.PartID = "att0"
	}
	return resp, nil
}

// findSent picks the message just sent: the newest own message that matches
// the text (and has pictures when pictures were sent), no older than the
// send minus a minute of clock skew.
func findSent(conv *kleinanzeigen.Conversation, selfID, text string, files int, sentAt time.Time) *kleinanzeigen.Message {
	var fallback *kleinanzeigen.Message
	for i := len(conv.Messages) - 1; i >= 0; i-- {
		m := &conv.Messages[i]
		if !m.IsFromMe(selfID) || m.Type != kleinanzeigen.MessageTypeText {
			continue
		}
		if m.Time().Before(sentAt.Add(-time.Minute)) {
			break
		}
		if strings.TrimSpace(m.Body()) == text && (files == 0) == (len(m.Attachments) == 0) {
			return m
		}
		if fallback == nil {
			fallback = m
		}
	}
	return fallback
}

// outgoingImage downloads a Matrix image and makes it a JPEG, the only format
// the website sends.
func (c *KleinanzeigenClient) outgoingImage(ctx context.Context, content *event.MessageEventContent) (*kleinanzeigen.OutgoingFile, error) {
	uri := content.URL
	if content.File != nil {
		uri = content.File.URL
	}
	data, err := c.UserLogin.Bridge.Bot.DownloadMedia(ctx, uri, content.File)
	if err != nil {
		return nil, fmt.Errorf("download image: %w", err)
	}
	mime := ""
	if content.Info != nil {
		mime = content.Info.MimeType
	}
	jpg, err := toJPEG(data, mime)
	if err != nil {
		return nil, err
	}
	name := fmt.Sprintf("attachment-0-%d.jpg", time.Now().UnixMilli())
	return &kleinanzeigen.OutgoingFile{Name: name, MimeType: "image/jpeg", Data: jpg}, nil
}

func toJPEG(data []byte, mime string) ([]byte, error) {
	if mime == "image/jpeg" || bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}) {
		return data, nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("unsupported image (%s): %w", mime, err)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, flatten(img), &jpeg.Options{Quality: 90}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func imageSize(data []byte) (int, int, bool) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, false
	}
	return cfg.Width, cfg.Height, true
}

// HandleMatrixReadReceipt marks the conversation read on Kleinanzeigen when
// the person reads the room.
func (c *KleinanzeigenClient) HandleMatrixReadReceipt(ctx context.Context, receipt *bridgev2.MatrixReadReceipt) error {
	convID := string(receipt.Portal.ID)
	if !c.mayWrite(convID) {
		return nil
	}
	c.mu.Lock()
	conv := c.convs[convID]
	c.mu.Unlock()
	if conv != nil && !conv.Unread && conv.UnreadMessagesCount == 0 {
		return nil
	}
	if err := c.session.MarkRead(ctx, convID); err != nil {
		return err
	}
	if conv != nil {
		c.mu.Lock()
		updated := *conv
		updated.Unread = false
		updated.UnreadMessagesCount = 0
		c.convs[convID] = &updated
		c.mu.Unlock()
	}
	return nil
}
