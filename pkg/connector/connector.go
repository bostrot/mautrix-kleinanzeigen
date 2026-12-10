// Package connector implements the bridgev2 network connector for
// Kleinanzeigen chats.
package connector

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mau.fi/util/configupgrade"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/id"
)

// KleinanzeigenConnector is the top-level bridgev2.NetworkConnector.
type KleinanzeigenConnector struct {
	Bridge *bridgev2.Bridge
	Config *Config
}

var _ bridgev2.NetworkConnector = (*KleinanzeigenConnector)(nil)

// Config is the network section of the bridge config.
type Config struct {
	// PollInterval is how often the inbox is checked, e.g. "15s".
	PollInterval string `yaml:"poll_interval"`
	// MaxBackoff caps the wait between retries after errors, e.g. "5m".
	MaxBackoff string `yaml:"max_backoff"`
	// ConversationLimit is how many of the newest conversations get a room
	// right after login. Older ones get one when a new message arrives.
	// 0 bridges all of them.
	ConversationLimit int `yaml:"conversation_limit"`
	// SendAllowlist limits what the bridge may write to Kleinanzeigen
	// (messages and read markers). Entries are conversation IDs, user IDs or
	// names of the other person. Empty allows every conversation.
	SendAllowlist []string `yaml:"send_allowlist"`
	// NetworkIcon is an MXC URI shown as the network's icon.
	NetworkIcon id.ContentURIString `yaml:"network_icon"`
	// LoginCheck makes the bridge invite-only; see [LoginCheck].
	LoginCheck LoginCheck `yaml:"login_check"`

	pollInterval time.Duration
	maxBackoff   time.Duration
}

// ExampleConfig is the network section of the generated config.
const ExampleConfig = `# How often to check Kleinanzeigen for new messages and conversations.
poll_interval: 15s
# After errors the bridge waits longer between checks, up to this.
max_backoff: 5m
# How many of the newest conversations get a room right after login.
# Older conversations get one when a new message arrives. 0 = all.
conversation_limit: 30
# Limit what the bridge may write to Kleinanzeigen (messages, read markers)
# to these conversations: conversation IDs, user IDs or names of the other
# person. Empty = every conversation. Useful while testing.
send_allowlist: []
# MXC URI of the Kleinanzeigen icon, shown as the network icon.
network_icon:
# Make the bridge invite-only: before a sign-in, ask this URL whether the
# Matrix account may use the bridge (POST {"matrix_user_id", "network"},
# answer {"allowed": true|false}). Empty url = no check. Existing logins are
# not affected.
login_check:
    url:
    token:
`

func upgradeConfig(helper configupgrade.Helper) {
	helper.Copy(configupgrade.Str, "poll_interval")
	helper.Copy(configupgrade.Str, "max_backoff")
	helper.Copy(configupgrade.Int, "conversation_limit")
	helper.Copy(configupgrade.List, "send_allowlist")
	helper.Copy(configupgrade.Str|configupgrade.Null, "network_icon")
	helper.Copy(configupgrade.Str|configupgrade.Null, "login_check", "url")
	helper.Copy(configupgrade.Str|configupgrade.Null, "login_check", "token")
}

func (c *Config) parse() error {
	var err error
	c.pollInterval = 15 * time.Second
	if c.PollInterval != "" {
		if c.pollInterval, err = time.ParseDuration(c.PollInterval); err != nil {
			return fmt.Errorf("network.poll_interval: %w", err)
		}
	}
	if c.pollInterval < 5*time.Second {
		c.pollInterval = 5 * time.Second
	}
	c.maxBackoff = 5 * time.Minute
	if c.MaxBackoff != "" {
		if c.maxBackoff, err = time.ParseDuration(c.MaxBackoff); err != nil {
			return fmt.Errorf("network.max_backoff: %w", err)
		}
	}
	if c.maxBackoff < c.pollInterval {
		c.maxBackoff = c.pollInterval
	}
	return nil
}

// mayWrite reports whether the allowlist lets the bridge write to a
// conversation with the given counterpart.
func (c *Config) mayWrite(convID, otherID, otherName string) bool {
	if c == nil || len(c.SendAllowlist) == 0 {
		return true
	}
	return slices.ContainsFunc(c.SendAllowlist, func(entry string) bool {
		entry = strings.TrimSpace(entry)
		return entry != "" && (entry == convID || entry == otherID || (otherName != "" && strings.EqualFold(entry, otherName)))
	})
}

func (k *KleinanzeigenConnector) Init(bridge *bridgev2.Bridge) {
	k.Bridge = bridge
}

func (k *KleinanzeigenConnector) Start(_ context.Context) error {
	return k.Config.parse()
}

func (k *KleinanzeigenConnector) GetName() bridgev2.BridgeName {
	var icon id.ContentURIString
	if k.Config != nil {
		icon = k.Config.NetworkIcon
	}
	return bridgev2.BridgeName{
		DisplayName:      "Kleinanzeigen",
		NetworkURL:       "https://www.kleinanzeigen.de",
		NetworkIcon:      icon,
		NetworkID:        "kleinanzeigen",
		BeeperBridgeType: "github.com/bostrot/mautrix-kleinanzeigen",
		DefaultPort:      29346,
	}
}

func (k *KleinanzeigenConnector) GetDBMetaTypes() database.MetaTypes {
	return database.MetaTypes{
		UserLogin: func() any {
			return &UserLoginMetadata{}
		},
	}
}

func (k *KleinanzeigenConnector) GetCapabilities() *bridgev2.NetworkGeneralCapabilities {
	return &bridgev2.NetworkGeneralCapabilities{}
}

func (k *KleinanzeigenConnector) GetBridgeInfoVersion() (info, capabilities int) {
	return 1, 1
}

func (k *KleinanzeigenConnector) GetConfig() (string, any, configupgrade.Upgrader) {
	if k.Config == nil {
		k.Config = &Config{}
	}
	return ExampleConfig, k.Config, configupgrade.SimpleUpgrader(upgradeConfig)
}

// UserLoginMetadata is stored per login.
type UserLoginMetadata struct {
	// Cookies are the website session cookies (access_token, refresh_token).
	Cookies map[string]string `json:"cookies"`
}

func (k *KleinanzeigenConnector) LoadUserLogin(_ context.Context, login *bridgev2.UserLogin) error {
	meta := login.Metadata.(*UserLoginMetadata)
	login.Client = newClient(k, login, meta.Cookies)
	return nil
}
