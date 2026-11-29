package connector

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/simplevent"
	"maunium.net/go/mautrix/bridgev2/status"
	"maunium.net/go/mautrix/event"

	"github.com/bostrot/mautrix-kleinanzeigen/pkg/kleinanzeigen"
)

// pageSize is how many conversations one inbox request asks for.
const pageSize = 50

// KleinanzeigenClient is one signed-in Kleinanzeigen account.
type KleinanzeigenClient struct {
	Main      *KleinanzeigenConnector
	UserLogin *bridgev2.UserLogin

	session *kleinanzeigen.Session

	stopMu sync.Mutex
	stop   context.CancelFunc
	done   chan struct{}

	mu sync.Mutex
	// lastSeen is the newest activity per conversation the poller handled.
	lastSeen map[string]time.Time
	// convs caches the latest list entry of each conversation (room info).
	convs map[string]*kleinanzeigen.Conversation
	// convLocks serialises sending and polling within a conversation, so a
	// message sent from Matrix is in the database before the poller sees it.
	convLocks map[string]*sync.Mutex
	// detailSeen marks conversations fetched in full, whose price is known.
	detailSeen map[string]bool
}

var (
	_ bridgev2.NetworkAPI                    = (*KleinanzeigenClient)(nil)
	_ bridgev2.BackfillingNetworkAPI         = (*KleinanzeigenClient)(nil)
	_ bridgev2.ReadReceiptHandlingNetworkAPI = (*KleinanzeigenClient)(nil)
)

func newClient(main *KleinanzeigenConnector, login *bridgev2.UserLogin, cookies map[string]string) *KleinanzeigenClient {
	c := &KleinanzeigenClient{
		Main:       main,
		UserLogin:  login,
		lastSeen:   make(map[string]time.Time),
		convs:      make(map[string]*kleinanzeigen.Conversation),
		convLocks:  make(map[string]*sync.Mutex),
		detailSeen: make(map[string]bool),
	}
	if cookies != nil {
		c.session = kleinanzeigen.NewSession(cookies)
		c.wireSession()
	}
	return c
}

// wireSession persists cookies the website rotates.
func (c *KleinanzeigenClient) wireSession() {
	c.session.OnCookiesChanged = func(cookies map[string]string) {
		meta := c.UserLogin.Metadata.(*UserLoginMetadata)
		meta.Cookies = cookies
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := c.UserLogin.Save(ctx); err != nil {
			c.UserLogin.Log.Err(err).Msg("Failed to save rotated session cookies")
		}
	}
}

func (c *KleinanzeigenClient) config() *Config {
	if c.Main != nil && c.Main.Config != nil {
		return c.Main.Config
	}
	cfg := &Config{}
	_ = cfg.parse()
	return cfg
}

func (c *KleinanzeigenClient) selfID() string {
	if id := c.session.UserID(); id != "" {
		return id
	}
	return string(c.UserLogin.ID)
}

func (c *KleinanzeigenClient) portalKey(convID string) networkid.PortalKey {
	return networkid.PortalKey{ID: networkid.PortalID(convID), Receiver: c.UserLogin.ID}
}

func (c *KleinanzeigenClient) convLock(convID string) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	l, ok := c.convLocks[convID]
	if !ok {
		l = &sync.Mutex{}
		c.convLocks[convID] = l
	}
	return l
}

// Connect starts the poller.
func (c *KleinanzeigenClient) Connect(ctx context.Context) {
	if c.session == nil {
		c.UserLogin.BridgeState.Send(status.BridgeState{StateEvent: status.StateBadCredentials, Error: "kaz-no-session", Message: "Not signed in"})
		return
	}
	c.stopMu.Lock()
	defer c.stopMu.Unlock()
	if c.stop != nil {
		return
	}
	runCtx, cancel := context.WithCancel(c.UserLogin.Log.WithContext(context.Background()))
	c.stop = cancel
	c.done = make(chan struct{})
	go c.run(runCtx, c.done)
}

// Disconnect stops the poller and waits for it.
func (c *KleinanzeigenClient) Disconnect() {
	c.stopMu.Lock()
	stop, done := c.stop, c.done
	c.stop, c.done = nil, nil
	c.stopMu.Unlock()
	if stop != nil {
		stop()
		<-done
	}
}

func (c *KleinanzeigenClient) IsLoggedIn() bool {
	return c.session != nil
}

// LogoutRemote stops bridging. The website session stays valid in other
// browsers; the bridge simply forgets its copy.
func (c *KleinanzeigenClient) LogoutRemote(_ context.Context) {
	c.Disconnect()
}

func (c *KleinanzeigenClient) IsThisUser(_ context.Context, userID networkid.UserID) bool {
	return string(userID) == c.selfID()
}

func (c *KleinanzeigenClient) run(ctx context.Context, done chan struct{}) {
	defer close(done)
	log := zerolog.Ctx(ctx)
	cfg := c.config()
	c.UserLogin.BridgeState.Send(status.BridgeState{StateEvent: status.StateConnecting})
	wait := cfg.pollInterval
	initial := true
	connected := false
	for {
		err := c.poll(ctx, initial)
		switch {
		case ctx.Err() != nil:
			return
		case err == nil:
			initial = false
			c.fillDetails(ctx, 3)
			wait = cfg.pollInterval
			if !connected {
				connected = true
				c.UserLogin.BridgeState.Send(status.BridgeState{StateEvent: status.StateConnected})
			}
		case errors.Is(err, kleinanzeigen.ErrLoggedOut):
			log.Warn().Err(err).Msg("Kleinanzeigen session ended")
			c.UserLogin.BridgeState.Send(status.BridgeState{
				StateEvent: status.StateBadCredentials,
				Error:      "kaz-logged-out",
				Message:    "The Kleinanzeigen session ended, please sign in again",
			})
			return
		default:
			wait = min(wait*2, cfg.maxBackoff)
			log.Warn().Err(err).Dur("retry_in", wait).Msg("Polling Kleinanzeigen failed")
			connected = false
			c.UserLogin.BridgeState.Send(status.BridgeState{
				StateEvent: status.StateTransientDisconnect,
				Error:      "kaz-poll-failed",
				Message:    err.Error(),
			})
		}
		// A little jitter keeps several logins from polling in lockstep.
		jitter := time.Duration(rand.Int64N(int64(wait/10) + 1))
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait + jitter):
		}
	}
}

// poll reads the inbox and hands new conversations and messages to the
// bridge. The first poll after connecting syncs every conversation: rooms
// are created for the newest ones and bridgev2 backfills what was missed
// while the bridge was down.
func (c *KleinanzeigenClient) poll(ctx context.Context, initial bool) error {
	cfg := c.config()
	limit := cfg.ConversationLimit
	for page := 0; ; page++ {
		list, err := c.session.ListConversations(ctx, page, pageSize)
		if err != nil {
			return err
		}
		allChanged := true
		for i := range list.Conversations {
			conv := &list.Conversations[i]
			index := page*pageSize + i
			changed, err := c.handleConversation(ctx, conv, initial, limit <= 0 || index < limit)
			if err != nil {
				return err
			}
			allChanged = allChanged && changed
		}
		// The inbox is sorted by activity: once a page has an unchanged
		// conversation, the later pages are unchanged too.
		if len(list.Conversations) < pageSize || (!initial && !allChanged) {
			return nil
		}
	}
}

// handleConversation processes one inbox entry and reports whether it had
// news.
func (c *KleinanzeigenClient) handleConversation(ctx context.Context, conv *kleinanzeigen.Conversation, initial, createPortal bool) (bool, error) {
	activity := conv.LastActivity()
	c.mu.Lock()
	seen, known := c.lastSeen[conv.ID]
	prev := c.convs[conv.ID]
	// The inbox has no price; keep the one a conversation fetch brought.
	if prev != nil && conv.AdPriceInEuroCent == nil {
		conv.AdPriceInEuroCent = prev.AdPriceInEuroCent
	}
	c.convs[conv.ID] = conv
	c.mu.Unlock()

	switch {
	case initial || !known:
		// Unknown to this run: let bridgev2 sync the room and backfill
		// anything newer than what the database has.
		c.queueResync(conv, createPortal || !initial, activity)
		c.setLastSeen(conv.ID, activity)
		return true, nil
	case activity.After(seen):
		if prev != nil && roomInfoChanged(prev, conv) {
			c.queueResync(conv, false, time.Time{})
		}
		return true, c.syncMessages(ctx, conv.ID, seen)
	default:
		if prev != nil && roomInfoChanged(prev, conv) {
			c.queueResync(conv, false, time.Time{})
		}
		return false, nil
	}
}

// fillDetails fetches a few conversations that have a room but whose price is
// not known yet, so room topics fill in without a burst of requests.
func (c *KleinanzeigenClient) fillDetails(ctx context.Context, n int) {
	limit := c.config().ConversationLimit
	c.mu.Lock()
	type entry struct {
		id   string
		when time.Time
	}
	var todo []entry
	for id, conv := range c.convs {
		if !c.detailSeen[id] {
			todo = append(todo, entry{id, conv.LastActivity()})
		}
	}
	c.mu.Unlock()
	// Newest first: those are the rooms that exist.
	slices.SortFunc(todo, func(a, b entry) int { return b.when.Compare(a.when) })
	if limit > 0 && len(todo) > limit {
		todo = todo[:limit]
	}
	for _, e := range todo[:min(n, len(todo))] {
		portal, err := c.UserLogin.Bridge.GetExistingPortalByKey(ctx, c.portalKey(e.id))
		if err != nil || portal == nil || portal.MXID == "" {
			c.mu.Lock()
			c.detailSeen[e.id] = true // no room to update; the next message brings it
			c.mu.Unlock()
			continue
		}
		detail, err := c.session.GetConversation(ctx, e.id)
		if err != nil {
			return
		}
		c.rememberDetail(detail)
	}
}

func (c *KleinanzeigenClient) setLastSeen(convID string, t time.Time) {
	c.mu.Lock()
	if t.After(c.lastSeen[convID]) {
		c.lastSeen[convID] = t
	} else if _, ok := c.lastSeen[convID]; !ok {
		c.lastSeen[convID] = t
	}
	c.mu.Unlock()
}

// syncMessages queues the messages of a conversation that are newer than
// since. bridgev2 drops IDs it already has, such as messages sent from Matrix.
func (c *KleinanzeigenClient) syncMessages(ctx context.Context, convID string, since time.Time) error {
	lock := c.convLock(convID)
	lock.Lock()
	defer lock.Unlock()
	detail, err := c.session.GetConversation(ctx, convID)
	if err != nil {
		return err
	}
	c.rememberDetail(detail)
	newest := since
	for i := range detail.Messages {
		msg := &detail.Messages[i]
		ts := msg.Time()
		if !ts.After(since) {
			continue
		}
		if ts.After(newest) {
			newest = ts
		}
		if !bridgeable(msg) {
			continue
		}
		c.queueMessage(detail, msg)
	}
	c.setLastSeen(convID, newest)
	return nil
}

func (c *KleinanzeigenClient) queueMessage(conv *kleinanzeigen.Conversation, msg *kleinanzeigen.Message) {
	data := &remoteMessage{conv: conv, msg: msg}
	c.UserLogin.QueueRemoteEvent(&simplevent.Message[*remoteMessage]{
		EventMeta: simplevent.EventMeta{
			Type:         bridgev2.RemoteEventMessage,
			PortalKey:    c.portalKey(conv.ID),
			Sender:       c.sender(conv, msg),
			Timestamp:    msg.Time(),
			CreatePortal: true,
			LogContext: func(z zerolog.Context) zerolog.Context {
				return z.Str("conversation_id", conv.ID).Str("message_id", msg.MessageID)
			},
		},
		Data:               data,
		ID:                 networkid.MessageID(msg.MessageID),
		ConvertMessageFunc: c.convertMessage,
	})
}

func (c *KleinanzeigenClient) queueResync(conv *kleinanzeigen.Conversation, createPortal bool, latest time.Time) {
	c.UserLogin.QueueRemoteEvent(&simplevent.ChatResync{
		EventMeta: simplevent.EventMeta{
			Type:         bridgev2.RemoteEventChatResync,
			PortalKey:    c.portalKey(conv.ID),
			CreatePortal: createPortal,
			LogContext: func(z zerolog.Context) zerolog.Context {
				return z.Str("conversation_id", conv.ID)
			},
		},
		ChatInfo:        c.chatInfo(conv),
		LatestMessageTS: latest,
	})
}

// rememberDetail takes what only a conversation fetch has (the ad price)
// into the cached inbox entry and updates the room the first time and
// whenever that changes it.
func (c *KleinanzeigenClient) rememberDetail(detail *kleinanzeigen.Conversation) {
	c.mu.Lock()
	cached := c.convs[detail.ID]
	first := !c.detailSeen[detail.ID]
	c.detailSeen[detail.ID] = true
	var info kleinanzeigen.Conversation
	if cached != nil {
		info = *cached
	} else {
		info = *detail
	}
	info.Messages = nil
	if detail.AdPriceInEuroCent != nil {
		info.AdPriceInEuroCent = detail.AdPriceInEuroCent
	}
	changed := cached != nil && cached.Price() != info.Price()
	c.convs[detail.ID] = &info
	c.mu.Unlock()
	if cached != nil && (first || changed) {
		c.queueResync(&info, false, time.Time{})
	}
}

// sender maps a message author to a bridge sender. Kleinanzeigen's own
// notices (payment and shipping) come from the bridge bot.
func (c *KleinanzeigenClient) sender(conv *kleinanzeigen.Conversation, msg *kleinanzeigen.Message) bridgev2.EventSender {
	if msg.Type == kleinanzeigen.MessageTypePaymentAndShiping {
		return bridgev2.EventSender{}
	}
	if msg.IsFromMe(c.selfID()) {
		return bridgev2.EventSender{IsFromMe: true, SenderLogin: c.UserLogin.ID, Sender: networkid.UserID(c.selfID())}
	}
	otherID, _ := conv.Counterpart()
	return bridgev2.EventSender{Sender: networkid.UserID(otherID)}
}

// roomInfoChanged reports whether anything shown in the room name, topic or
// avatar changed.
func roomInfoChanged(a, b *kleinanzeigen.Conversation) bool {
	_, an := a.Counterpart()
	_, bn := b.Counterpart()
	return a.AdTitle != b.AdTitle || a.AdStatus != b.AdStatus || a.Price() != b.Price() ||
		a.AdImage != b.AdImage || an != bn
}

// chatInfo describes a conversation's room: named after the other person and
// the ad, with the ad's title, price, status and link as topic and its
// picture as avatar.
func (c *KleinanzeigenClient) chatInfo(conv *kleinanzeigen.Conversation) *bridgev2.ChatInfo {
	otherID, otherName := conv.Counterpart()
	selfID := c.selfID()
	name := conv.AdTitle
	if otherName != "" {
		name = otherName + " · " + conv.AdTitle
	}
	roomType := database.RoomTypeDM
	info := &bridgev2.ChatInfo{
		Name: &name,
		Type: &roomType,
		Members: &bridgev2.ChatMemberList{
			IsFull:      true,
			OtherUserID: networkid.UserID(otherID),
			MemberMap: bridgev2.ChatMemberMap{
				networkid.UserID(selfID): {
					EventSender: bridgev2.EventSender{IsFromMe: true, SenderLogin: c.UserLogin.ID, Sender: networkid.UserID(selfID)},
					Membership:  event.MembershipJoin,
				},
				networkid.UserID(otherID): {
					EventSender: bridgev2.EventSender{Sender: networkid.UserID(otherID)},
					Membership:  event.MembershipJoin,
					UserInfo:    &bridgev2.UserInfo{Name: &otherName},
				},
			},
		},
		CanBackfill:                true,
		ExcludeChangesFromTimeline: true,
	}
	// The inbox has no prices. Until a conversation fetch brought it, the
	// topic is left alone rather than set without the price.
	c.mu.Lock()
	priceKnown := c.detailSeen[conv.ID]
	c.mu.Unlock()
	if priceKnown || conv.AdPriceInEuroCent != nil || conv.AdPriceType == "FREE" || conv.AdPriceType == "GIVE_AWAY" {
		topic := roomTopic(conv)
		info.Topic = &topic
	}
	if img := conv.AdImageURL(); img != "" {
		info.Avatar = &bridgev2.Avatar{
			ID: networkid.AvatarID(img),
			Get: func(ctx context.Context) ([]byte, error) {
				return c.session.FetchPublic(ctx, img)
			},
		}
	}
	return info
}

func roomTopic(conv *kleinanzeigen.Conversation) string {
	parts := []string{conv.AdTitle}
	if p := conv.Price(); p != "" {
		parts = append(parts, p)
	}
	switch conv.AdStatus {
	case "", "ACTIVE":
	case "DELETED":
		parts = append(parts, "Anzeige gelöscht")
	case "PAUSED":
		parts = append(parts, "Anzeige pausiert")
	default:
		parts = append(parts, strings.ToLower(conv.AdStatus))
	}
	if u := conv.AdURL(); u != "" {
		parts = append(parts, u)
	}
	return strings.Join(parts, " · ")
}

// GetChatInfo is called when bridgev2 creates or refreshes a room.
func (c *KleinanzeigenClient) GetChatInfo(ctx context.Context, portal *bridgev2.Portal) (*bridgev2.ChatInfo, error) {
	convID := string(portal.ID)
	c.mu.Lock()
	conv := c.convs[convID]
	c.mu.Unlock()
	if conv == nil {
		detail, err := c.session.GetConversation(ctx, convID)
		if err != nil {
			return nil, err
		}
		c.rememberDetail(detail)
		c.mu.Lock()
		conv = c.convs[convID]
		c.mu.Unlock()
	}
	return c.chatInfo(conv), nil
}

// GetUserInfo names a Kleinanzeigen user. Names come from the conversations;
// there is no profile picture in the messagebox.
func (c *KleinanzeigenClient) GetUserInfo(_ context.Context, ghost *bridgev2.Ghost) (*bridgev2.UserInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, conv := range c.convs {
		if id, name := conv.Counterpart(); id == string(ghost.ID) && name != "" {
			return &bridgev2.UserInfo{Name: &name}, nil
		}
		if id, name := conv.Self(); id == string(ghost.ID) && name != "" {
			return &bridgev2.UserInfo{Name: &name}, nil
		}
	}
	return nil, nil
}
