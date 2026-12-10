package connector

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"

	"github.com/bostrot/mautrix-kleinanzeigen/pkg/kleinanzeigen"
)

const (
	flowBrowser  = "browser"
	flowPassword = "password"
	flowCookie   = "cookie"
)

func (k *KleinanzeigenConnector) GetLoginFlows() []bridgev2.LoginFlow {
	return []bridgev2.LoginFlow{
		{
			Name:        "Sign in on Kleinanzeigen",
			Description: "Sign in on the Kleinanzeigen website in a browser window; the bridge takes over that session.",
			ID:          flowBrowser,
		},
		{
			Name:        "E-mail and password",
			Description: "Sign in with your Kleinanzeigen e-mail address and password.",
			ID:          flowPassword,
		},
		{
			Name:        "Paste session cookie",
			Description: "Paste the refresh_token cookie of www.kleinanzeigen.de from a signed-in browser.",
			ID:          flowCookie,
		},
	}
}

func (k *KleinanzeigenConnector) CreateLogin(ctx context.Context, user *bridgev2.User, flowID string) (bridgev2.LoginProcess, error) {
	if k.Config != nil {
		if err := k.Config.LoginCheck.mayLogIn(ctx, user.MXID); err != nil {
			return nil, err
		}
	}
	switch flowID {
	case flowBrowser:
		return &BrowserLogin{main: k, user: user}, nil
	case flowPassword:
		return &PasswordLogin{main: k, user: user}, nil
	case flowCookie:
		return &CookieLogin{main: k, user: user}, nil
	}
	return nil, fmt.Errorf("unknown login flow %q", flowID)
}

// BrowserLogin opens the website's login page in the client's web view and
// collects the session cookies once the person is signed in. Matrix clients
// without a web view (and the bot's login command) ask for the cookies
// instead.
type BrowserLogin struct {
	main *KleinanzeigenConnector
	user *bridgev2.User
}

var _ bridgev2.LoginProcessCookies = (*BrowserLogin)(nil)

func (l *BrowserLogin) Cancel() {}

func (l *BrowserLogin) Start(_ context.Context) (*bridgev2.LoginStep, error) {
	cookie := func(name string, required bool) bridgev2.LoginCookieField {
		return bridgev2.LoginCookieField{
			ID:       name,
			Required: required,
			Sources: []bridgev2.LoginCookieFieldSource{{
				Type:         bridgev2.LoginCookieTypeCookie,
				Name:         name,
				CookieDomain: "www.kleinanzeigen.de",
			}},
		}
	}
	return &bridgev2.LoginStep{
		Type:         bridgev2.LoginStepTypeCookies,
		StepID:       "de.kleinanzeigen.browser",
		Instructions: "Sign in to Kleinanzeigen. The window closes by itself once you are in.",
		CookiesParams: &bridgev2.LoginCookiesParams{
			URL:       kleinanzeigen.WebBaseURL + "/m-einloggen.html?targetUrl=/m-nachrichten.html",
			UserAgent: kleinanzeigen.UserAgent,
			Fields: []bridgev2.LoginCookieField{
				cookie("refresh_token", true),
				cookie("access_token", false),
			},
			// The login page lives on login.kleinanzeigen.de and sends the
			// person back to the messages page.
			WaitForURLPattern: `^https://www\.kleinanzeigen\.de/m-nachrichten\.html`,
		},
	}, nil
}

func (l *BrowserLogin) SubmitCookies(ctx context.Context, cookies map[string]string) (*bridgev2.LoginStep, error) {
	return finishLogin(ctx, l.main, l.user, cookies)
}

// CookieLogin takes a pasted cookie.
type CookieLogin struct {
	main *KleinanzeigenConnector
	user *bridgev2.User
}

var _ bridgev2.LoginProcessUserInput = (*CookieLogin)(nil)

func (l *CookieLogin) Cancel() {}

func (l *CookieLogin) Start(_ context.Context) (*bridgev2.LoginStep, error) {
	return &bridgev2.LoginStep{
		Type:   bridgev2.LoginStepTypeUserInput,
		StepID: "de.kleinanzeigen.cookie",
		Instructions: "Sign in on www.kleinanzeigen.de in your browser, open the developer tools " +
			"(Application → Cookies → https://www.kleinanzeigen.de) and copy the value of the " +
			"refresh_token cookie. A whole Cookie header works too.",
		UserInputParams: &bridgev2.LoginUserInputParams{
			Fields: []bridgev2.LoginInputDataField{{
				Type: bridgev2.LoginInputFieldTypePassword,
				ID:   "cookie",
				Name: "refresh_token cookie",
			}},
		},
	}, nil
}

func (l *CookieLogin) SubmitUserInput(ctx context.Context, input map[string]string) (*bridgev2.LoginStep, error) {
	return finishLogin(ctx, l.main, l.user, kleinanzeigen.ParseCookies(input["cookie"]))
}

// PasswordLogin signs in with e-mail and password, with a code step when the
// account has one.
type PasswordLogin struct {
	main  *KleinanzeigenConnector
	user  *bridgev2.User
	login *kleinanzeigen.PasswordLogin
}

var _ bridgev2.LoginProcessUserInput = (*PasswordLogin)(nil)

func (l *PasswordLogin) Cancel() {}

func (l *PasswordLogin) Start(_ context.Context) (*bridgev2.LoginStep, error) {
	return &bridgev2.LoginStep{
		Type:         bridgev2.LoginStepTypeUserInput,
		StepID:       "de.kleinanzeigen.password",
		Instructions: "Enter your Kleinanzeigen e-mail address and password.",
		UserInputParams: &bridgev2.LoginUserInputParams{
			Fields: []bridgev2.LoginInputDataField{
				{Type: bridgev2.LoginInputFieldTypeEmail, ID: "email", Name: "E-mail"},
				{Type: bridgev2.LoginInputFieldTypePassword, ID: "password", Name: "Password"},
			},
		},
	}, nil
}

func (l *PasswordLogin) SubmitUserInput(ctx context.Context, input map[string]string) (*bridgev2.LoginStep, error) {
	var cookies map[string]string
	var challenge *kleinanzeigen.Challenge
	var err error
	if code, ok := input["code"]; ok && l.login != nil {
		cookies, challenge, err = l.login.SubmitCode(ctx, code)
	} else {
		email, password := strings.TrimSpace(input["email"]), input["password"]
		if email == "" || password == "" {
			return nil, errors.New("e-mail and password are required")
		}
		l.login = kleinanzeigen.NewPasswordLogin()
		cookies, challenge, err = l.login.Start(ctx, email, password)
	}
	if err != nil {
		return nil, err
	}
	if challenge != nil {
		return &bridgev2.LoginStep{
			Type:         bridgev2.LoginStepTypeUserInput,
			StepID:       "de.kleinanzeigen.code",
			Instructions: challenge.Prompt,
			UserInputParams: &bridgev2.LoginUserInputParams{
				Fields: []bridgev2.LoginInputDataField{{
					Type: bridgev2.LoginInputFieldType2FACode,
					ID:   "code",
					Name: "Code",
				}},
			},
		}, nil
	}
	return finishLogin(ctx, l.main, l.user, cookies)
}

// finishLogin checks the cookies by fetching a token and the inbox, then
// creates (or refreshes) the user login.
func finishLogin(ctx context.Context, main *KleinanzeigenConnector, user *bridgev2.User, cookies map[string]string) (*bridgev2.LoginStep, error) {
	if cookies["refresh_token"] == "" && cookies["access_token"] == "" {
		return nil, errors.New("no refresh_token cookie given")
	}
	sess := kleinanzeigen.NewSession(cookies)
	if _, err := sess.Token(ctx); err != nil {
		return nil, fmt.Errorf("the session does not work: %w", err)
	}
	userID := sess.UserID()
	if userID == "" {
		return nil, errors.New("could not tell which Kleinanzeigen account this is")
	}
	name := "Kleinanzeigen " + userID
	if list, err := sess.ListConversations(ctx, 0, 1); err == nil && len(list.Conversations) > 0 {
		if _, selfName := list.Conversations[0].Self(); selfName != "" {
			name = selfName + " (" + userID + ")"
		}
	}

	ul, err := user.NewLogin(ctx, &database.UserLogin{
		ID:         networkid.UserLoginID(userID),
		RemoteName: name,
		Metadata:   &UserLoginMetadata{Cookies: sess.Cookies()},
	}, &bridgev2.NewLoginParams{
		DeleteOnConflict: true,
		LoadUserLogin: func(ctx context.Context, login *bridgev2.UserLogin) error {
			// Signing in again replaces the running client of that login.
			if old, ok := login.Client.(*KleinanzeigenClient); ok {
				old.Disconnect()
			}
			c := newClient(main, login, nil)
			c.session = sess
			c.wireSession()
			login.Client = c
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	go ul.Client.Connect(ul.Log.WithContext(context.Background()))
	return &bridgev2.LoginStep{
		Type:         bridgev2.LoginStepTypeComplete,
		StepID:       "de.kleinanzeigen.complete",
		Instructions: "Signed in to Kleinanzeigen as " + name,
		CompleteParams: &bridgev2.LoginCompleteParams{
			UserLoginID: ul.ID,
			UserLogin:   ul,
		},
	}, nil
}
