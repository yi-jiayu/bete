package bete

import (
	"context"
	"log"
	"regexp"
)

// botToken matches a bot token in a Telegram API URL, which HTTP client errors include.
var botToken = regexp.MustCompile(`bot[0-9]+:[A-Za-z0-9_-]+`)

// redact is err's message without any bot token in it, so it can be logged.
func redact(err error) string {
	return botToken.ReplaceAllString(err.Error(), "bot<redacted>")
}

func captureError(ctx context.Context, err error) {
	log.Printf("captured error: %s", redact(err))
}

func captureMessage(ctx context.Context, msg string) {
	log.Printf("captured message: %s", msg)
}
