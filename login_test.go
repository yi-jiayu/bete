package bete

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeUserLister struct {
	users []UserEventCount
	err   error
}

func (f fakeUserLister) UsersByActivity(context.Context) ([]UserEventCount, error) {
	return f.users, f.err
}

func postForm(values url.Values) *http.Request {
	r := httptest.NewRequest("POST", "/recap/login", strings.NewReader(values.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

func TestTelegramLogin(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	clock := &fixedClock{t: now}
	signer := newTokenSigner(t, "k1")
	l := TelegramLogin{ClientID: 123456, Keys: signer.keys(), Nonces: NewNonces("123456:secret", clock), Clock: clock}

	t.Run("form", func(t *testing.T) {
		form, err := l.LoginForm(httptest.NewRequest("GET", "/recap", nil))
		require.NoError(t, err)
		assert.Contains(t, string(form), `action="/recap/login"`)
		assert.Regexp(t, `client_id:\s+123456\s*,`, string(form))
		assert.Contains(t, string(form), `https://oauth.telegram.org/js/telegram-login.js`)
		assert.Contains(t, string(form), `class="tg-auth-button"`)
		assert.Contains(t, string(form), `<input type="hidden" name="return" value="/recap">`)
	})
	t.Run("a nonce from the form logs in", func(t *testing.T) {
		form, err := l.LoginForm(httptest.NewRequest("GET", "/recap", nil))
		require.NoError(t, err)
		m := regexp.MustCompile(`nonce: "([^"]+)"`).FindStringSubmatch(string(form))
		require.Len(t, m, 2)
		claims := validClaims(now)
		claims["nonce"] = m[1]
		id, err := l.Authenticate(postForm(url.Values{"id_token": {signer.token(t, claims)}}))
		assert.NoError(t, err)
		assert.Equal(t, int64(100710735), id)
	})
	t.Run("a nonce we didn't issue", func(t *testing.T) {
		_, err := l.Authenticate(postForm(url.Values{"id_token": {signer.token(t, validClaims(now))}}))
		assert.Error(t, err)
	})
	t.Run("a bare user_id proves nothing", func(t *testing.T) {
		_, err := l.Authenticate(postForm(url.Values{"user_id": {"100710735"}}))
		assert.Error(t, err)
	})
}

func TestDevLogin_Authenticate(t *testing.T) {
	l := DevLogin{}
	for value, want := range map[string]int64{"100710735": 100710735} {
		id, err := l.Authenticate(postForm(url.Values{"user_id": {value}}))
		assert.NoError(t, err)
		assert.Equal(t, want, id)
	}
	for _, bad := range []string{"", "abc", "0", "-5", "1.5"} {
		_, err := l.Authenticate(postForm(url.Values{"user_id": {bad}}))
		assert.Error(t, err, "user_id=%q", bad)
	}
}

func TestDevLogin_LoginForm(t *testing.T) {
	l := DevLogin{Users: fakeUserLister{users: []UserEventCount{{UserID: 10001737, Events: 343}, {UserID: 5, Events: 2}}}}
	form, err := l.LoginForm(httptest.NewRequest("GET", "/recap", nil))
	require.NoError(t, err)
	assert.Contains(t, string(form), `list="dev-users"`)
	assert.Contains(t, string(form), `<option value="10001737">343 events</option>`)
	assert.Contains(t, string(form), `<input type="hidden" name="return" value="/recap">`)
	assert.Less(t, strings.Index(string(form), `value="10001737"`), strings.Index(string(form), `value="5"`), "keeps the order it was given")
	assert.NotContains(t, string(form), "View recap", "the login form isn't specific to the recap")

	_, err = DevLogin{Users: fakeUserLister{err: errors.New("boom")}}.LoginForm(httptest.NewRequest("GET", "/recap", nil))
	assert.Error(t, err)
}

func TestSQLUserLister_UsersByActivity(t *testing.T) {
	tx := getDatabaseTx()
	defer tx.Rollback()

	a, b, c := randomInt64ID(), randomInt64ID(), randomInt64ID()
	now := time.Now()
	for user, n := range map[int64]int{a: 1, b: 3, c: 2} {
		for i := 0; i < n; i++ {
			insertActivity(t, tx, user, "eta_refresh", now, `{"stop_id": "x"}`)
		}
	}
	users, err := SQLUserLister{DB: tx}.UsersByActivity(context.Background())
	require.NoError(t, err)

	var ours []UserEventCount
	for _, u := range users {
		if u.UserID == a || u.UserID == b || u.UserID == c {
			ours = append(ours, u)
		}
	}
	assert.Equal(t, []UserEventCount{{b, 3}, {c, 2}, {a, 1}}, ours)
	for i := 1; i < len(users); i++ {
		assert.GreaterOrEqual(t, users[i-1].Events, users[i].Events, "most active first")
	}
}

func TestChooseLoginMethod(t *testing.T) {
	base := LoginConfig{BotToken: "123456:secret", Keys: staticKeySet{}, Clock: RealClock{}, Users: fakeUserLister{}}
	with := func(f func(*LoginConfig)) LoginConfig {
		c := base
		f(&c)
		return c
	}
	tests := []struct {
		name    string
		config  LoginConfig
		want    string
		wantErr bool
	}{
		{"default is telegram", base, "telegram", false},
		{"explicit telegram", with(func(c *LoginConfig) { c.Method = "telegram" }), "telegram", false},
		{"telegram needs a bot token with an id", with(func(c *LoginConfig) { c.BotToken = "token" }), "", true},
		{"dev with development", with(func(c *LoginConfig) { c.Method, c.Environment = "dev", "development" }), "dev", false},
		{"dev with ENVIRONMENT unset", with(func(c *LoginConfig) { c.Method = "dev" }), "", true},
		{"dev with production", with(func(c *LoginConfig) { c.Method, c.Environment = "dev", "production" }), "", true},
		{"telegram ignores development", with(func(c *LoginConfig) { c.Environment = "development" }), "telegram", false},
		{"unknown method", with(func(c *LoginConfig) { c.Method = "magic" }), "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ChooseLoginMethod(tt.config)
			if tt.wantErr {
				assert.Error(t, err)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			switch tt.want {
			case "telegram":
				assert.IsType(t, TelegramLogin{}, got)
			case "dev":
				assert.IsType(t, DevLogin{}, got)
			}
		})
	}
}
