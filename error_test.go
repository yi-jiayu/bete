package bete

import (
	"fmt"
	"net/url"
	"testing"

	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
)

func TestRedact(t *testing.T) {
	err := &url.Error{Op: "Post", URL: "https://api.telegram.org/bot123456:AAH-secret_x/sendMessage", Err: fmt.Errorf("connection refused")}
	assert.Equal(t, `Post "https://api.telegram.org/bot<redacted>/sendMessage": connection refused`, redact(err))
	assert.NotContains(t, redact(errors.Wrap(err, "error sending")), "secret", "even when wrapped")
	assert.Equal(t, "Forbidden: bot was blocked by the user", redact(fmt.Errorf("Forbidden: bot was blocked by the user")))
}
