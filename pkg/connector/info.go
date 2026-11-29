package connector

import (
	"context"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/event"

	"github.com/bostrot/mautrix-kleinanzeigen/pkg/kleinanzeigen"
)

// GetChatInfo returns Matrix room metadata for a Kleinanzeigen conversation.
func (c *KleinanzeigenClient) GetChatInfo(ctx context.Context, portal *bridgev2.Portal) (*bridgev2.ChatInfo, error) {
	convID := string(portal.ID)

	detail, err := kleinanzeigen.GetConversation(c.Auth, c.UserID, convID)
	if err != nil {
		return nil, err
	}
	conv := &detail.Conversation
	if conv.OtherParty == nil {
		conv.OtherParty = conv.Counterparty(c.UserID)
	}

	// Cache the other party.
	if conv.OtherParty != nil {
		c.mu.Lock()
		if c.convOtherParty == nil {
			c.convOtherParty = make(map[string]*kleinanzeigen.ConvUser)
		}
		c.convOtherParty[convID] = conv.OtherParty
		c.mu.Unlock()
	}

	roomType := database.RoomTypeDM
	name := conv.AdTitle
	if conv.OtherParty != nil && conv.OtherParty.AccountName != "" {
		name = conv.OtherParty.AccountName + " – " + conv.AdTitle
	}

	memberMap := make(bridgev2.ChatMemberMap)
	memberMap[networkid.UserID(c.UserID)] = bridgev2.ChatMember{
		EventSender: bridgev2.EventSender{
			Sender:      networkid.UserID(c.UserID),
			IsFromMe:    true,
			SenderLogin: c.UserLogin.ID,
		},
		Membership: event.MembershipJoin,
	}
	var otherUserID networkid.UserID
	if conv.OtherParty != nil {
		otherUserID = networkid.UserID(conv.OtherParty.ID)
		memberMap[networkid.UserID(conv.OtherParty.ID)] = bridgev2.ChatMember{
			EventSender: bridgev2.EventSender{Sender: networkid.UserID(conv.OtherParty.ID)},
			Membership:  event.MembershipJoin,
		}
	}

	return &bridgev2.ChatInfo{
		Name: &name,
		Type: &roomType,
		Members: &bridgev2.ChatMemberList{
			IsFull:      true,
			MemberMap:   memberMap,
			OtherUserID: otherUserID,
		},
		CanBackfill: true,
	}, nil
}
