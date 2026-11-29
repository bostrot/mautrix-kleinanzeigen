package kleinanzeigen

import (
	"fmt"
	"os"
	"time"
)

const (
	// DefaultPollInterval is how often the client polls for new messages.
	DefaultPollInterval = 10 * time.Second
)

// --------------------------------------------------------------------------
// Event types
// --------------------------------------------------------------------------

// ConnectedEvent fires once when the polling loop starts successfully.
type ConnectedEvent struct{}

// NewMessageEvent fires when a new message arrives in a conversation.
type NewMessageEvent struct {
	ConversationID string
	Message        Message
	AdTitle        string
	OtherParty     *ConvUser
}

// NewConversationEvent fires when a previously-unseen conversation is found on startup
// (triggers a ChatResync so the Matrix room is created/updated).
type NewConversationEvent struct {
	Conversation Conversation
}

// --------------------------------------------------------------------------
// PollingClient
// --------------------------------------------------------------------------

// PollingClient polls the Kleinanzeigen API for new conversations and messages.
// It emits typed events on the Events channel and closes it when stopped.
type PollingClient struct {
	Auth     string // Bearer token or cookie string
	UserID   string
	Interval time.Duration // how often to poll; defaults to DefaultPollInterval

	Events chan any

	stop chan struct{}
}

// NewPollingClient creates a PollingClient ready to start.
func NewPollingClient(auth, userID string) *PollingClient {
	return &PollingClient{
		Auth:     auth,
		UserID:   userID,
		Interval: DefaultPollInterval,
		Events:   make(chan any, 200),
		stop:     make(chan struct{}),
	}
}

// Start begins polling in the background. It returns immediately.
// The caller must drain Events and should call Close when done.
func (p *PollingClient) Start() error {
	// Verify credentials before starting.
	// Note: This may fail if the extracted cookies don't contain the auth cookie,
	// even though the Playwright browser auth was successful. We log the error but continue.
	if _, err := GetSelf(p.Auth); err != nil {
		// For now, just log - the browser authenticated successfully via Playwright
		// even if the extracted cookies don't work for the API
		fmt.Fprintf(os.Stderr, "WARNING: Auth check failed, but browser auth succeeded: %v\n", err)
	}
	go p.loop()
	return nil
}

// Close signals the polling loop to stop.
func (p *PollingClient) Close() {
	select {
	case <-p.stop:
	default:
		close(p.stop)
	}
}

// loop is the main polling goroutine.
func (p *PollingClient) loop() {
	defer close(p.Events)

	// lastMsgID tracks the newest seen message ID per conversation.
	lastMsgID := make(map[string]string)
	// knownConvIDs tracks conversations already emitted as NewConversationEvent.
	knownConvIDs := make(map[string]bool)

	ticker := time.NewTicker(p.intervalOrDefault())
	defer ticker.Stop()

	// Emit connected immediately.
	p.emit(&ConnectedEvent{})

	// First run: load all conversations and seed lastMsgID so we don't replay old messages.
	p.seedConversations(lastMsgID, knownConvIDs)

	for {
		select {
		case <-p.stop:
			return
		case <-ticker.C:
			p.poll(lastMsgID, knownConvIDs)
		}
	}
}

// seedConversations loads existing conversations on startup and emits NewConversationEvents
// without emitting messages (so we don't replay history on every restart).
func (p *PollingClient) seedConversations(lastMsgID map[string]string, knownConvIDs map[string]bool) {
	resp, err := ListConversations(p.Auth, p.UserID, 0, 50)
	if err != nil {
		return
	}
	for _, conv := range resp.Conversations {
		conv.OtherParty = conv.Counterparty(p.UserID)
		knownConvIDs[conv.ID] = true
		p.emit(&NewConversationEvent{Conversation: conv})

		// Record the last message ID so we only surface truly new messages later.
		if conv.LastMessage != nil && conv.LastMessage.EffectiveID() != "" {
			lastMsgID[conv.ID] = conv.LastMessage.EffectiveID()
		}
	}
}

// poll fetches recent conversations and emits events for any new messages.
func (p *PollingClient) poll(lastMsgID map[string]string, knownConvIDs map[string]bool) {
	resp, err := ListConversations(p.Auth, p.UserID, 0, 50)
	if err != nil {
		return
	}

	for _, conv := range resp.Conversations {
		conv.OtherParty = conv.Counterparty(p.UserID)
		// New conversation discovered.
		if !knownConvIDs[conv.ID] {
			knownConvIDs[conv.ID] = true
			p.emit(&NewConversationEvent{Conversation: conv})
		}

		// Check if there are new messages since the last seen one.
		afterID := lastMsgID[conv.ID]
		msgs, err := GetMessages(p.Auth, p.UserID, conv.ID, 20, afterID)
		if err != nil {
			continue
		}

		// msgs arrive newest-first; iterate oldest-first.
		for i := len(msgs) - 1; i >= 0; i-- {
			msg := msgs[i]
			msgID := msg.EffectiveID()
			if msgID == "" || msgID == afterID {
				continue
			}
			p.emit(&NewMessageEvent{
				ConversationID: conv.ID,
				Message:        msg,
				AdTitle:        conv.AdTitle,
				OtherParty:     conv.Counterparty(p.UserID),
			})
			lastMsgID[conv.ID] = msgID
		}
	}
}

func (p *PollingClient) emit(event any) {
	select {
	case p.Events <- event:
	default:
		// Drop if buffer full (shouldn't happen under normal load).
	}
}

func (p *PollingClient) intervalOrDefault() time.Duration {
	if p.Interval > 0 {
		return p.Interval
	}
	return DefaultPollInterval
}
