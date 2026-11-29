package connector

import "fmt"

// wrapSendErr wraps an error to indicate it occurred during a message send.
func wrapSendErr(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("send to Kleinanzeigen failed: %w", err)
}
