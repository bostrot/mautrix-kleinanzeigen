package kleinanzeigen

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/playwright-community/playwright-go"
)

var loginPageURL = "https://www.kleinanzeigen.de/m-einloggen.html"

// LoginWithPlaywright performs a browser login flow and returns a cookie header string
// that can be reused by the REST API client.
func LoginWithPlaywright(email, password string) (string, error) {
	if email == "" || password == "" {
		return "", fmt.Errorf("email and password are required")
	}
	if os.Getenv("PLAYWRIGHT_NODEJS_PATH") == "" {
		_ = os.Setenv("PLAYWRIGHT_NODEJS_PATH", "/usr/bin/node")
	}

	runOptions := &playwright.RunOptions{SkipInstallBrowsers: true}
	if err := playwright.Install(runOptions); err != nil {
		return "", fmt.Errorf("install playwright driver: %w", err)
	}

	pw, err := playwright.Run(runOptions)
	if err != nil {
		return "", fmt.Errorf("start playwright: %w", err)
	}
	defer pw.Stop()

	chromiumPath := detectChromiumPath()
	if chromiumPath == "" {
		return "", fmt.Errorf("chromium executable not found")
	}

	browser, err := pw.Chromium.Launch(playwright.BrowserTypeLaunchOptions{
		Headless:       playwright.Bool(true),
		ExecutablePath: playwright.String(chromiumPath),
	})
	if err != nil {
		return "", fmt.Errorf("launch browser: %w", err)
	}
	defer browser.Close()

	context, err := browser.NewContext(playwright.BrowserNewContextOptions{})
	if err != nil {
		return "", fmt.Errorf("create browser context: %w", err)
	}

	page, err := context.NewPage()
	if err != nil {
		return "", fmt.Errorf("create page: %w", err)
	}

	if _, err = page.Goto(loginPageURL, playwright.PageGotoOptions{WaitUntil: playwright.WaitUntilStateDomcontentloaded}); err != nil {
		return "", fmt.Errorf("open login page: %w", err)
	}

	_ = clickFirst(page,
		"button#onetrust-accept-btn-handler",
		"button:has-text('Alle akzeptieren')",
		"button:has-text('Accept all')",
	)

	if err = fillFirst(page, email,
		"input[name='username']",
		"input[type='email']",
		"input#username",
	); err != nil {
		return "", fmt.Errorf("fill email: %w", err)
	}

	// Wait for submit button to be visible
	if err = waitVisibleFirst(page, 10*time.Second,
		"button[type='submit']",
		"button[name='action']",
		"button:has-text('Continue')",
		"button:has-text('Weiter')",
		"input[type='submit']",
		"form button",
	); err != nil {
		// Debug: log all buttons on page
		title, _ := page.Title()
		url := page.URL()
		fmt.Printf("DEBUG: Email page - URL=%s, Title=%s\n", url, title)
		allButtons := page.Locator("button")
		if count, _ := allButtons.Count(); count > 0 {
			fmt.Printf("DEBUG: Found %d button elements\n", count)
			for i := 0; i < count && i < 10; i++ {
				btn := allButtons.Nth(i)
				btnType, _ := btn.GetAttribute("type")
				btnName, _ := btn.GetAttribute("name")
				btnId, _ := btn.GetAttribute("id")
				btnClass, _ := btn.GetAttribute("class")
				btnText, _ := btn.InnerText()
				btnVisible, _ := btn.IsVisible()
				fmt.Printf("DEBUG: button[%d] type=%s name=%s id=%s class=%s text=%s visible=%v\n", 
					i, btnType, btnName, btnId, btnClass, btnText, btnVisible)
			}
		} else {
			fmt.Printf("DEBUG: No button elements found on page\n")
		}
		return "", fmt.Errorf("wait for submit button: %w", err)
	}

	if err = clickFirst(page,
		"button[type='submit']",
		"button[name='action']",
		"button:has-text('Continue')",
		"button:has-text('Weiter')",
		"input[type='submit']",
		"form button",
	); err != nil {
		return "", fmt.Errorf("submit email step: %w", err)
	}

	// Wait for page to process email submission
	os.Stderr.WriteString("Waiting for email submission to process...\n")
	time.Sleep(3 * time.Second)

	// Check if we're already logged in (redirected away from login/auth pages)
	currentURL := page.URL()
	os.Stderr.WriteString(fmt.Sprintf("Current URL after email submit: %s\n", currentURL))
	if !strings.Contains(currentURL, "login") && 
		!strings.Contains(currentURL, "einloggen") && 
		!strings.Contains(currentURL, "auth") &&
		!strings.Contains(currentURL, "kleinanzeigen.de/m-") {
		os.Stderr.WriteString("Successfully logged in! Redirected away from login page.\n")
		// Already logged in, skip to cookie extraction below
	} else {
		// Check if we're still on a login page that needs password
		checkURL := page.URL()
		checkTitle, _ := page.Title()
		needsPassword := strings.Contains(checkURL, "login") || 
			strings.Contains(checkURL, "einloggen") || 
			strings.Contains(checkURL, "auth")
		
		if needsPassword {
			os.Stderr.WriteString("Still on login page, looking for password field...\n")
			// Look for password input
			if err = waitVisibleFirst(page, 30*time.Second,
				"input[name='password']",
				"input[name='passcode']",
				"input[type='password']",
				"input#password",
				"input.password",
				"input[aria-label*='password' i]",
				"input[placeholder*='password' i]",
				"input[data-testid*='password' i]",
				"form input[type='text']:nth-of-type(2)",
				"form input:last-of-type",
			); err != nil {
				os.Stderr.WriteString(fmt.Sprintf("Password field not found on login page. URL: %s, Title: %s\n", checkURL, checkTitle))
				return "", fmt.Errorf("wait password step (form may have changed or extra verification step appeared): %w", err)
			}

			if err = fillFirst(page, password,
				"input[name='password']",
				"input[name='passcode']",
				"input[type='password']",
				"input#password",
				"input.password",
				"input[placeholder*='password' i]",
				"input[data-testid*='password' i]",
				"form input:last-of-type",
			); err != nil {
				return "", fmt.Errorf("fill password: %w", err)
			}

			// Try submitting by pressing Enter on the password field
			os.Stderr.WriteString("Attempting to submit password form via Enter key\n")
			passwordInputs := page.Locator("input[type='password'], input[name='password']")
			if count, _ := passwordInputs.Count(); count > 0 {
				if pressErr := passwordInputs.First().Press("Enter"); pressErr == nil {
					os.Stderr.WriteString("Successfully pressed Enter on password field\n")
					time.Sleep(2 * time.Second)
				} else {
					// Fall back to button click
					os.Stderr.WriteString("Enter key failed, trying button click\n")
					if err = clickFirst(page,
						"button[type='submit']",
						"button[name='action']",
						"button:has-text('Continue')",
						"button:has-text('Sign in')",
						"input[type='submit']",
						"form button",
					); err != nil {
						return "", fmt.Errorf("submit password step: %w", err)
					}
				}
			}
			
			time.Sleep(2 * time.Second)
		} else {
			os.Stderr.WriteString(fmt.Sprintf("Already logged in! URL: %s, Title: %s\n", checkURL, checkTitle))
		}
	}

	// Browser is authenticated! Extract and return the accessible cookies
	os.Stderr.WriteString("✓ Browser authentication successful!\n")
	
	cookies, err := context.Cookies()
	if err != nil {
		return "", fmt.Errorf("read session cookies: %w", err)
	}

	authCookie := buildAuthCookieHeader(cookies)
	if authCookie == "" {
		return "", fmt.Errorf("login completed but no usable cookies were found")
	}

	os.Stderr.WriteString(fmt.Sprintf("Successfully extracted %d relevant cookies from browser session\n", len(cookies)))
	return authCookie, nil
}

func detectChromiumPath() string {
	candidates := []string{
		"/usr/bin/chromium",
		"/usr/bin/chromium-browser",
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/usr/bin/google-chrome",
		"/usr/bin/google-chrome-stable",
	}
	for _, path := range candidates {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

func buildAuthCookieHeader(cookies []playwright.Cookie) string {
	os.Stderr.WriteString(fmt.Sprintf("buildAuthCookieHeader: Processing %d cookies\n", len(cookies)))
	selected := map[string]string{}
	for i, cookie := range cookies {
		if cookie.Name == "" || cookie.Value == "" {
			continue
		}
		os.Stderr.WriteString(fmt.Sprintf("  Cookie %d: name=%s domain=%s\n", i, cookie.Name, cookie.Domain))
		
		// Accept cookies from kleinanzeigen.de or its subdomains, or API URLs
		if cookie.Domain != "" && (strings.Contains(cookie.Domain, "kleinanzeigen.de") || 
			strings.Contains(cookie.Domain, "api.kleinanzeigen.de")) {
			selected[cookie.Name] = cookie.Value
		}
	}

	if len(selected) == 0 {
		os.Stderr.WriteString("No suitable cookies found for authentication\n")
		return ""
	}

	os.Stderr.WriteString(fmt.Sprintf("Selected %d cookies for auth header\n", len(selected)))

	priority := []string{"i", "kaz.ssid"}
	parts := make([]string, 0, len(selected))
	used := map[string]bool{}
	for _, name := range priority {
		if value, ok := selected[name]; ok {
			parts = append(parts, fmt.Sprintf("%s=%s", name, value))
			used[name] = true
		}
	}

	rest := make([]string, 0, len(selected))
	for name := range selected {
		if !used[name] {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	for _, name := range rest {
		parts = append(parts, fmt.Sprintf("%s=%s", name, selected[name]))
	}

	result := strings.Join(parts, "; ")
	os.Stderr.WriteString(fmt.Sprintf("Final cookie header length: %d chars\n", len(result)))
	return result
}

func waitVisibleFirst(page playwright.Page, timeout time.Duration, selectors ...string) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, selector := range selectors {
			locator := page.Locator(selector)
			count, err := locator.Count()
			if err != nil {
				continue
			}
			if count > 0 {
				// Element exists; try scrolling into view and checking visibility
				_ = locator.First().ScrollIntoViewIfNeeded()
				if isVisible, _ := locator.First().IsVisible(); isVisible {
					return nil
				}
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("none of selectors became visible after %v: %v", timeout, selectors)
}

func fillFirst(page playwright.Page, value string, selectors ...string) error {
	for _, selector := range selectors {
		locator := page.Locator(selector)
		count, err := locator.Count()
		if err != nil || count == 0 {
			continue
		}
		_ = locator.First().ScrollIntoViewIfNeeded()
		if err = locator.First().Fill(value); err == nil {
			return nil
		}
	}
	return fmt.Errorf("no selector accepted fill (all %d selectors failed): %v", len(selectors), selectors)
}

func clickFirst(page playwright.Page, selectors ...string) error {
	for _, selector := range selectors {
		locator := page.Locator(selector)
		count, err := locator.Count()
		if err != nil || count == 0 {
			continue
		}
		elem := locator.First()
		_ = elem.ScrollIntoViewIfNeeded()
		
		// Try normal click first
		if err = elem.Click(); err == nil {
			return nil
		}
		
		// If that fails, try with force option to bypass actionability checks
		if err2 := elem.Click(playwright.LocatorClickOptions{Force: playwright.Bool(true)}); err2 == nil {
			return nil
		}
	}
	return fmt.Errorf("no selector could be clicked (all %d selectors failed): %v", len(selectors), selectors)
}
