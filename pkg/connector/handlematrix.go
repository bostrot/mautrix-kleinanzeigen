package connector

import (
	"context"
	"fmt"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/event"

	"github.com/bostrot/mautrix-kleinanzeigen/pkg/kleinanzeigen"
)

// GetCapabilities returns the Matrix room features supported by this connector.
func (c *KleinanzeigenClient) GetCapabilities(_ context.Context, _ *bridgev2.Portal) *event.RoomFeatures {
	return &event.RoomFeatures{
		// Kleinanzeigen messaging is text-only at the API level.
		// Delete, reactions, etc. are not supported by the API.
	}
}

// HandleMatrixMessage bridges a Matrix message → Kleinanzeigen.
func (c *KleinanzeigenClient) HandleMatrixMessage(ctx context.Context, msg *bridgev2.MatrixMessage) (*bridgev2.MatrixMessageResponse, error) {
	content := msg.Content
	if content == nil {
		return nil, wrapSendErr(fmt.Errorf("empty message content"))
	}

	convID := string(msg.Portal.ID)

	var text string
	switch content.MsgType {
	case event.MsgText, event.MsgNotice:
		text = content.Body
	case event.MsgEmote:
		text = "* " + content.Body
	default:
		return nil, wrapSendErr(fmt.Errorf("unsupported message type: %s", content.MsgType))
	}

	msgID, err := kleinanzeigen.SendMessage(c.Auth, c.UserID, convID, text)
	if err != nil {
		return nil, wrapSendErr(err)
	}

	return &bridgev2.MatrixMessageResponse{
		DB: &database.Message{
			ID:       networkid.MessageID(msgID),
			SenderID: networkid.UserID(c.UserID),
		},
	}, nil
}
