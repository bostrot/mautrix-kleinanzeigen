package connector

import (
	"context"
	"time"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/networkid"

	"github.com/bostrot/mautrix-kleinanzeigen/pkg/kleinanzeigen"
)

// FetchMessages backfills a conversation. The messagebox returns a whole
// conversation in one response, so paging happens here: forward returns
// everything after the anchor, backward the Count messages before it.
func (c *KleinanzeigenClient) FetchMessages(ctx context.Context, params bridgev2.FetchMessagesParams) (*bridgev2.FetchMessagesResponse, error) {
	convID := string(params.Portal.ID)
	conv, err := c.session.GetConversation(ctx, convID)
	if err != nil {
		return nil, err
	}
	var msgs []*kleinanzeigen.Message
	for i := range conv.Messages {
		if bridgeable(&conv.Messages[i]) {
			msgs = append(msgs, &conv.Messages[i])
		}
	}

	var anchorID string
	var anchorTS time.Time
	if a := params.AnchorMessage; a != nil {
		anchorID, anchorTS = string(a.ID), a.Timestamp
	}
	window, hasMore := backfillWindow(msgs, anchorID, anchorTS, params.Forward, params.Count)

	out := make([]*bridgev2.BackfillMessage, 0, len(window))
	for _, m := range window {
		converted, err := c.convertMessage(ctx, params.Portal, c.backfillIntent(ctx, params.Portal, conv, m), &remoteMessage{conv: conv, msg: m})
		if err != nil {
			continue
		}
		out = append(out, &bridgev2.BackfillMessage{
			ConvertedMessage: converted,
			Sender:           c.sender(conv, m),
			ID:               networkid.MessageID(m.MessageID),
			Timestamp:        m.Time(),
		})
	}
	c.mu.Lock()
	if _, ok := c.convs[convID]; !ok {
		conv.Messages = nil
		c.convs[convID] = conv
	}
	c.mu.Unlock()
	return &bridgev2.FetchMessagesResponse{
		Messages: out,
		HasMore:  hasMore,
		Forward:  params.Forward,
		// Backfilled history is old news; the website keeps its own unread
		// state, which the poller does not touch.
		MarkRead: !conv.Unread && conv.NumUnread == 0,
	}, nil
}

// backfillIntent picks who uploads a backfilled picture: the sender's ghost,
// or the bridge bot.
func (c *KleinanzeigenClient) backfillIntent(ctx context.Context, portal *bridgev2.Portal, conv *kleinanzeigen.Conversation, m *kleinanzeigen.Message) bridgev2.MatrixAPI {
	if len(m.Attachments) == 0 {
		return nil
	}
	intent, ok := portal.GetIntentFor(ctx, c.sender(conv, m), c.UserLogin, bridgev2.RemoteEventMessage)
	if !ok {
		return nil
	}
	return intent
}

// backfillWindow picks the messages for one backfill request. The anchor
// splits the list, by ID when it is a Kleinanzeigen message, else by time:
// forward returns everything after it, backward the count messages before it.
func backfillWindow(msgs []*kleinanzeigen.Message, anchorID string, anchorTS time.Time, forward bool, count int) ([]*kleinanzeigen.Message, bool) {
	split := len(msgs)
	if forward {
		split = 0
	}
	if anchorID != "" || !anchorTS.IsZero() {
		split = len(msgs)
		for i, m := range msgs {
			if anchorID != "" && m.MessageID == anchorID {
				split = i
				if forward {
					split = i + 1
				}
				break
			}
			if m.Time().After(anchorTS) {
				split = i
				break
			}
		}
	}
	if forward {
		return msgs[split:], false
	}
	start := 0
	if count > 0 && split > count {
		start = split - count
	}
	return msgs[start:split], start > 0
}
