// Package connector implements the bridgev2 network interface for Kleinanzeigen.
package connector

import (
	"context"
	"fmt"
	"strings"

	"go.mau.fi/util/configupgrade"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
)

// KleinanzeigenConnector is the top-level bridgev2.NetworkConnector.
type KleinanzeigenConnector struct {
	Bridge *bridgev2.Bridge
	Config *Config
}

var _ bridgev2.NetworkConnector = (*KleinanzeigenConnector)(nil)

func (k *KleinanzeigenConnector) Init(bridge *bridgev2.Bridge) {
	k.Bridge = bridge
}

func (k *KleinanzeigenConnector) Start(_ context.Context) error {
	return nil
}

func (k *KleinanzeigenConnector) GetName() bridgev2.BridgeName {
	return bridgev2.BridgeName{
		DisplayName:      "Kleinanzeigen",
		NetworkURL:       "https://www.kleinanzeigen.de",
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

func (k *KleinanzeigenConnector) GetConfig() (string, any, configupgrade.Upgrader) {
	if k.Config == nil {
		k.Config = &Config{}
	}
	return ExampleConfig, k.Config, configupgrade.SimpleUpgrader(func(configupgrade.Helper) {})
}

func (k *KleinanzeigenConnector) LoadUserLogin(_ context.Context, login *bridgev2.UserLogin) error {
	meta := login.Metadata.(*UserLoginMetadata)
	login.Client = &KleinanzeigenClient{
		UserLogin: login,
		UserID:    meta.UserID,
		Username:  meta.Username,
		Auth:      meta.Auth,
	}
	return nil
}

func (k *KleinanzeigenConnector) GetLoginFlows() []bridgev2.LoginFlow {
	return []bridgev2.LoginFlow{
		{
			Name:        "Login with Email & Password (Auth0)",
			Description: "Login using your Kleinanzeigen email and password via Auth0 OAuth2",
			ID:          "kaz-login-password",
		},
		{
			Name:        "Login with Browser Cookie",
			Description: "Login using browser session cookies `i` and `kaz.ssid`. Open kleinanzeigen.de, get cookies from DevTools, paste here.",
			ID:          "kaz-login-cookie",
		},
	}
}

func (k *KleinanzeigenConnector) CreateLogin(_ context.Context, user *bridgev2.User, flowID string) (bridgev2.LoginProcess, error) {
	switch flowID {
	case "kaz-login-password":
		return &PasswordLoginProcess{User: user}, nil
	case "kaz-login-cookie":
		return &CookieLoginProcess{User: user}, nil
	default:
		return nil, fmt.Errorf("unknown login flow ID: %s", flowID)
	}
}

func (k *KleinanzeigenConnector) GetBridgeInfoVersion() (info, capabilities int) {
	return 1, 1
}

// --------------------------------------------------------------------------
// Metadata
// --------------------------------------------------------------------------

// UserLoginMetadata stores persistent credentials per user.
type UserLoginMetadata struct {
	UserID   string `json:"user_id"`
	Username string `json:"username"`
	// Auth holds either a Bearer session token or a raw cookie string.
	Auth string `json:"auth"`
}

// --------------------------------------------------------------------------
// Login: Password (Auth0 OAuth2)
// --------------------------------------------------------------------------

type PasswordLoginProcess struct {
	User *bridgev2.User
}

var _ bridgev2.LoginProcessUserInput = (*PasswordLoginProcess)(nil)

func (p *PasswordLoginProcess) Cancel() {}

func (p *PasswordLoginProcess) Start(ctx context.Context) (*bridgev2.LoginStep, error) {
	return &bridgev2.LoginStep{
		Type:         bridgev2.LoginStepTypeUserInput,
		StepID:       "kaz-login-password-creds",
		Instructions: "Enter your Kleinanzeigen email address and password.",
		UserInputParams: &bridgev2.LoginUserInputParams{
			Fields: []bridgev2.LoginInputDataField{
				{ID: "email", Name: "Email", Type: bridgev2.LoginInputFieldTypeEmail},
				{ID: "password", Name: "Password", Type: bridgev2.LoginInputFieldTypePassword},
			},
		},
	}, nil
}

func (p *PasswordLoginProcess) SubmitUserInput(ctx context.Context, input map[string]string) (*bridgev2.LoginStep, error) {
	email := input["email"]
	password := input["password"]
	if email == "" || password == "" {
		return nil, fmt.Errorf("email and password are required")
	}

	// Try Auth0 OAuth2 resource owner password grant
	userID, token, err := kazLoginAuth0(email, password)
	if err != nil {
		return nil, fmt.Errorf("login failed: %w", err)
	}

	return finishLogin(ctx, p.User, userID, token)
}

// --------------------------------------------------------------------------
// Login: Cookie
// --------------------------------------------------------------------------


type CookieLoginProcess struct {
	User *bridgev2.User
}

var _ bridgev2.LoginProcessUserInput = (*CookieLoginProcess)(nil)

func (c *CookieLoginProcess) Cancel() {}

func (c *CookieLoginProcess) Start(ctx context.Context) (*bridgev2.LoginStep, error) {
	return &bridgev2.LoginStep{
		Type:         bridgev2.LoginStepTypeUserInput,
		StepID:       "kaz-login-cookie-input",
		Instructions: "Open kleinanzeigen.de in your browser, open DevTools → Application → Cookies, and copy the value of the `i` and `kaz.ssid` cookies. Paste them here in the format: `i=<value>; kaz.ssid=<value>`",
		UserInputParams: &bridgev2.LoginUserInputParams{
			Fields: []bridgev2.LoginInputDataField{
				{ID: "cookies", Name: "Cookie string", Type: bridgev2.LoginInputFieldTypeUsername},
			},
		},
	}, nil
}

func (c *CookieLoginProcess) SubmitUserInput(ctx context.Context, input map[string]string) (*bridgev2.LoginStep, error) {
	cookies := input["cookies"]
	if cookies == "" {
		return nil, fmt.Errorf("cookie string is required")
	}

	self, err := kazGetSelf(cookies)
	if err != nil {
		return nil, fmt.Errorf("cookie auth failed: %w", err)
	}

	return finishLogin(ctx, c.User, self.ID, cookies)
}

// --------------------------------------------------------------------------
// Shared login helper
// --------------------------------------------------------------------------

func finishLogin(ctx context.Context, user *bridgev2.User, userID, auth string) (*bridgev2.LoginStep, error) {
	// Try to get self info from the API, but don't fail if it doesn't work
	// (the extracted cookies may not be sufficient for API calls even though browser auth succeeded)
	var username, displayName string
	
	self, err := kazGetSelf(auth)
	if err == nil {
		// API call succeeded, use the real info
		username = self.UserName
		displayName = self.DisplayName
	} else {
		// API call failed, use the userID (email) as fallback
		// Extract a reasonable username from the email
		username = userID
		if idx := strings.Index(userID, "@"); idx >= 0 {
			username = userID[:idx]
		}
		displayName = userID
	}

	ul, err := user.NewLogin(ctx, &database.UserLogin{
		ID:         networkid.UserLoginID(username),
		RemoteName: displayName,
		Metadata: &UserLoginMetadata{
			UserID:   userID,
			Username: username,
			Auth:     auth,
		},
	}, &bridgev2.NewLoginParams{
		LoadUserLogin: func(ctx context.Context, login *bridgev2.UserLogin) error {
			login.Client = &KleinanzeigenClient{
				UserLogin: login,
				UserID:    userID,
				Username:  username,
				Auth:      auth,
			}
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	ul.Client.Connect(ul.Log.WithContext(ctx))

	return &bridgev2.LoginStep{
		Type:         bridgev2.LoginStepTypeComplete,
		StepID:       "kaz-login-complete",
		Instructions: fmt.Sprintf("Logged in as %s (%s)", displayName, username),
		CompleteParams: &bridgev2.LoginCompleteParams{
			UserLoginID: ul.ID,
			UserLogin:   ul,
		},
	}, nil
}
