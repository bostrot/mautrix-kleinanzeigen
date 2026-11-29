package connector

// Config holds Kleinanzeigen-specific bridge configuration.
// Currently no extra fields are needed — credentials are stored per-user via the login flow.
type Config struct {
	// PollIntervalSeconds controls how often (in seconds) the bridge polls the
	// Kleinanzeigen API for new messages. Defaults to 10.
	PollIntervalSeconds int `yaml:"poll_interval_seconds"`
}

// ExampleConfig is the default/example YAML block shown in the generated config file.
const ExampleConfig = `network:
    # How often (in seconds) to poll Kleinanzeigen for new messages.
    # Lower values mean faster message delivery but more API requests.
    poll_interval_seconds: 10
`
