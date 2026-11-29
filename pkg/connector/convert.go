package connector

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/rs/zerolog"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/event"

	"github.com/bostrot/mautrix-kleinanzeigen/pkg/kleinanzeigen"
)

// remoteMessage is a Kleinanzeigen message with its conversation.
type remoteMessage struct {
	conv *kleinanzeigen.Conversation
	msg  *kleinanzeigen.Message
}

// bridgeable reports whether a message shows up in Matrix. Rating prompts
// ("rate this user") are website UI, not messages.
func bridgeable(msg *kleinanzeigen.Message) bool {
	if msg.MessageID == "" {
		return false
	}
	switch msg.Type {
	case kleinanzeigen.MessageTypeInteractionRating, kleinanzeigen.MessageTypeTransactionRating:
		return false
	case kleinanzeigen.MessageTypePaymentAndShiping:
		return msg.TextShort != "" || msg.Title != "" || msg.Text != ""
	}
	return msg.Body() != "" || len(msg.Attachments) > 0
}

// convertMessage turns a Kleinanzeigen message into Matrix events: the text,
// then one image event per picture.
func (c *KleinanzeigenClient) convertMessage(ctx context.Context, portal *bridgev2.Portal, intent bridgev2.MatrixAPI, data *remoteMessage) (*bridgev2.ConvertedMessage, error) {
	msg := data.msg
	var parts []*bridgev2.ConvertedMessagePart

	if msg.Type == kleinanzeigen.MessageTypePaymentAndShiping {
		text := strings.TrimSpace(msg.TextShort)
		if text == "" {
			text = strings.TrimSpace(msg.Title)
		}
		if msg.Text != "" && msg.Text != text {
			text += "\n" + stripTags(msg.Text)
		}
		parts = append(parts, &bridgev2.ConvertedMessagePart{
			Type:    event.EventMessage,
			Content: &event.MessageEventContent{MsgType: event.MsgNotice, Body: "Kleinanzeigen: " + text},
		})
		return &bridgev2.ConvertedMessage{Parts: parts}, nil
	}

	if body := msg.Body(); body != "" {
		parts = append(parts, &bridgev2.ConvertedMessagePart{
			Type:    event.EventMessage,
			Content: &event.MessageEventContent{MsgType: event.MsgText, Body: body},
		})
	}
	for i := range msg.Attachments {
		att := &msg.Attachments[i]
		parts = append(parts, c.convertAttachment(ctx, portal, intent, att, i))
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("message %s has no content", msg.MessageID)
	}
	return &bridgev2.ConvertedMessage{Parts: parts}, nil
}

func (c *KleinanzeigenClient) convertAttachment(ctx context.Context, portal *bridgev2.Portal, intent bridgev2.MatrixAPI, att *kleinanzeigen.Attachment, index int) *bridgev2.ConvertedMessagePart {
	partID := networkid.PartID(fmt.Sprintf("att%d", index))
	name := att.Title
	if name == "" {
		name = fmt.Sprintf("bild-%d.jpg", index+1)
	}
	failed := func(err error) *bridgev2.ConvertedMessagePart {
		zerolog.Ctx(ctx).Err(err).Str("attachment", name).Msg("Failed to bridge picture")
		return &bridgev2.ConvertedMessagePart{
			ID:      partID,
			Type:    event.EventMessage,
			Content: &event.MessageEventContent{MsgType: event.MsgNotice, Body: "Bild konnte nicht übertragen werden: " + name},
		}
	}
	if intent == nil {
		return failed(fmt.Errorf("no Matrix intent"))
	}
	data, mime, err := c.session.DownloadAttachment(ctx, att)
	if err != nil {
		return failed(err)
	}
	if mime == "" {
		mime = "image/jpeg"
	}
	if path.Ext(name) == "" {
		name += ".jpg"
	}
	content := &event.MessageEventContent{
		MsgType: event.MsgImage,
		Body:    name,
		Info:    &event.FileInfo{MimeType: mime, Size: len(data)},
	}
	if w, h, ok := imageSize(data); ok {
		content.Info.Width, content.Info.Height = w, h
	}
	content.URL, content.File, err = intent.UploadMedia(ctx, portal.MXID, data, name, mime)
	if err != nil {
		return failed(err)
	}
	return &bridgev2.ConvertedMessagePart{ID: partID, Type: event.EventMessage, Content: content}
}

func stripTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}
