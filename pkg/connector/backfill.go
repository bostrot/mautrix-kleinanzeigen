package connector

import (
	"context"
	"time"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/event"

	"github.com/bostrot/mautrix-kleinanzeigen/pkg/kleinanzeigen"
)

// FetchMessages implements bridgev2.BackfillingNetworkAPI for paginated message history.
func (c *KleinanzeigenClient) FetchMessages(ctx context.Context, params bridgev2.FetchMessagesParams) (*bridgev2.FetchMessagesResponse, error) {
	convID := string(params.Portal.ID)

	var afterID string
	if params.AnchorMessage != nil && params.Forward {
		afterID = string(params.AnchorMessage.ID)
	}

	msgs, err := kleinanzeigen.GetMessages(c.Auth, c.UserID, convID, params.Count, afterID)
	if err != nil {
		return nil, err
	}

	var intent bridgev2.MatrixAPI
	if c.UserLogin != nil && c.UserLogin.Bridge != nil {
		intent = c.UserLogin.Bridge.Bot
	}

	// msgs arrive newest-first; iterate oldest-first for backfill ordering.
	backfill := make([]*bridgev2.BackfillMessage, 0, len(msgs))
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := &msgs[i]
		msgID := msg.EffectiveID()
		if msgID == "" {
			continue
		}

		isFromMe := msg.IsFromMe(c.UserID)
		sender := bridgev2.EventSender{
			Sender:   networkid.UserID(msg.SenderID),
			IsFromMe: isFromMe,
		}
		if isFromMe && c.UserLogin != nil {
			sender.SenderLogin = c.UserLogin.ID
		}

		ts := msg.Timestamp()
		if ts.IsZero() {
			ts = time.Now()
		}

		converted, convErr := convertPostToMatrix(ctx, intent, string(params.Portal.MXID), msg)
		if convErr != nil {
			fallbackBody := msg.EffectiveText()
			if fallbackBody == "" {
				fallbackBody = "(empty message)"
			}
			converted = &bridgev2.ConvertedMessage{Parts: []*bridgev2.ConvertedMessagePart{{
				ID:   networkid.PartID(""),
				Type: event.EventMessage,
				Content: &event.MessageEventContent{
					MsgType: event.MsgText,
					Body:    fallbackBody,
				},
			}}}
		}

		backfill = append(backfill, &bridgev2.BackfillMessage{
			ConvertedMessage: converted,
			Sender:           sender,
			ID:               networkid.MessageID(msgID),
			Timestamp:        ts,
		})
	}

	hasMore := len(msgs) >= params.Count

	return &bridgev2.FetchMessagesResponse{
		Messages: backfill,
		HasMore:  hasMore,
		MarkRead: params.Forward,
	}, nil
}
