package connector

import (
	"context"
	"fmt"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/event"

	"github.com/bostrot/mautrix-kleinanzeigen/pkg/kleinanzeigen"
)

// convertMessage converts a Kleinanzeigen message to bridgev2 converted parts.
func convertMessage(msg *kleinanzeigen.Message) []*bridgev2.ConvertedMessagePart {
	switch msg.EffectiveType() {
	case "IMAGE":
		return convertImageMessage(msg)
	case "BID":
		return convertBidMessage(msg)
	default:
		return convertTextMessage(msg)
	}
}

func convertTextMessage(msg *kleinanzeigen.Message) []*bridgev2.ConvertedMessagePart {
	body := msg.EffectiveText()
	if body == "" {
		body = "(empty message)"
	}
	return []*bridgev2.ConvertedMessagePart{
		{
			ID:   networkid.PartID(""),
			Type: event.EventMessage,
			Content: &event.MessageEventContent{
				MsgType: event.MsgText,
				Body:    body,
			},
		},
	}
}

func convertImageMessage(msg *kleinanzeigen.Message) []*bridgev2.ConvertedMessagePart {
	if msg.ImageURL == "" {
		return convertTextMessage(msg)
	}
	// Image messages are represented as a notice with the direct URL.
	// A production implementation would download and reupload via the Matrix media API.
	return []*bridgev2.ConvertedMessagePart{
		{
			ID:   networkid.PartID(""),
			Type: event.EventMessage,
			Content: &event.MessageEventContent{
				MsgType: event.MsgNotice,
				Body:    fmt.Sprintf("[image] %s", msg.ImageURL),
			},
		},
	}
}

func convertBidMessage(msg *kleinanzeigen.Message) []*bridgev2.ConvertedMessagePart {
	body := msg.EffectiveText()
	if body == "" {
		body = "(price offer)"
	} else {
		body = fmt.Sprintf("💰 Price offer: %s", body)
	}
	return []*bridgev2.ConvertedMessagePart{
		{
			ID:   networkid.PartID(""),
			Type: event.EventMessage,
			Content: &event.MessageEventContent{
				MsgType: event.MsgNotice,
				Body:    body,
			},
		},
	}
}

// convertPostToMatrix converts a stored Kleinanzeigen message (for backfill) to a
// full bridgev2.ConvertedMessage.
func convertPostToMatrix(_ context.Context, _ bridgev2.MatrixAPI, _ string, msg *kleinanzeigen.Message) (*bridgev2.ConvertedMessage, error) {
	return &bridgev2.ConvertedMessage{
		Parts: convertMessage(msg),
	}, nil
}
