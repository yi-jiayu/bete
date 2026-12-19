package bete

import (
	"bytes"
	"context"
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"github.com/pkg/errors"
)

// LoginMethod proves who a user is. The web handlers don't know which one they have.
type LoginMethod interface {
	// LoginForm returns the HTML shown on the login page. It must submit a form
	// POST to /recap/login, with a "return" field set to loginReturnPath(r) so the
	// user comes back to the page they logged in from. It can fail because some
	// methods need data, such as DevLogin's list of users.
	LoginForm(r *http.Request) (template.HTML, error)
	// Authenticate checks a POST /recap/login request and returns the Telegram
	// user ID it proves, or an error.
	Authenticate(r *http.Request) (int64, error)
}

var telegramLoginTemplate = template.Must(template.New("telegram_login").Parse(`<form id="telegram-login" method="post" action="/recap/login">
  <input type="hidden" name="id_token" id="telegram-id-token">
  <input type="hidden" name="return" value="{{ .Return }}">
</form>
<button type="button" class="tg-auth-button" id="telegram-login-button">Sign In with Telegram</button>
<p id="telegram-login-error" role="alert" hidden></p>
<script async src="https://oauth.telegram.org/js/telegram-login.js?6"></script>
<script>
document.getElementById('telegram-login-button').addEventListener('click', function () {
  Telegram.Login.auth({client_id: {{ .ClientID }}, scope: ['profile'], nonce: {{ .Nonce }}}, function (result) {
    if (!result || !result.id_token) {
      var el = document.getElementById('telegram-login-error');
      el.textContent = (result && result.error) || 'Login was cancelled.';
      el.hidden = false;
      return;
    }
    document.getElementById('telegram-id-token').value = result.id_token;
    document.getElementById('telegram-login').submit();
  });
});
</script>`))

// TelegramLogin authenticates users with Telegram's OpenID Connect login.
type TelegramLogin struct {
	// ClientID is the bot's ID, which is also the audience of its ID tokens.
	ClientID int64
	Keys     KeySet
	Nonces   Nonces
	Clock    Clock
}

func (l TelegramLogin) LoginForm(r *http.Request) (template.HTML, error) {
	var buf bytes.Buffer
	data := struct {
		ClientID int64
		Nonce    string
		Return   string
	}{l.ClientID, l.Nonces.Issue(), loginReturnPath(r)}
	if err := telegramLoginTemplate.Execute(&buf, data); err != nil {
		return "", errors.Wrap(err, "error rendering telegram login form")
	}
	return template.HTML(buf.String()), nil
}

func (l TelegramLogin) Authenticate(r *http.Request) (int64, error) {
	if err := r.ParseForm(); err != nil {
		return 0, errors.Wrap(err, "error parsing form")
	}
	return VerifyTelegramIDToken(r.Context(), r.PostForm.Get("id_token"), l.Keys, strconv.FormatInt(l.ClientID, 10), l.Clock.Now(), l.Nonces.Check)
}

// UserEventCount is how many activity events a user has recorded.
type UserEventCount struct {
	UserID int64
	Events int
}

type UserLister interface {
	// UsersByActivity lists every user with recorded activity, most active first.
	UsersByActivity(ctx context.Context) ([]UserEventCount, error)
}

type SQLUserLister struct {
	DB Conn
}

func (l SQLUserLister) UsersByActivity(ctx context.Context) ([]UserEventCount, error) {
	rows, err := l.DB.Query(`select user_id, count(*) from user_activity group by user_id order by count(*) desc, user_id`)
	if err != nil {
		return nil, errors.Wrap(err, "error querying users")
	}
	defer rows.Close()
	var users []UserEventCount
	for rows.Next() {
		var u UserEventCount
		if err := rows.Scan(&u.UserID, &u.Events); err != nil {
			return users, errors.Wrap(err, "error scanning user")
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return users, errors.Wrap(err, "error iterating users")
	}
	return users, nil
}

var devLoginTemplate = template.Must(template.New("dev_login").Parse(`<form method="post" action="/recap/login">
  <input type="hidden" name="return" value="{{ .Return }}">
  <p>Development login: log in as any user.</p>
  <label for="dev-user-id">User ID</label>
  <input id="dev-user-id" name="user_id" list="dev-users" inputmode="numeric" pattern="[0-9]+" autocomplete="off"
    placeholder="Type to search" required>
  <datalist id="dev-users">
    {{- range .Users }}
    <option value="{{ .UserID }}">{{ .Events }} events</option>
    {{- end }}
  </datalist>
  <button type="submit">Log in</button>
</form>`))

// DevLogin lets a developer pick any user from a list. It proves nothing, so it
// must never be used outside local development.
type DevLogin struct {
	Users UserLister
}

func (l DevLogin) LoginForm(r *http.Request) (template.HTML, error) {
	users, err := l.Users.UsersByActivity(r.Context())
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	data := struct {
		Users  []UserEventCount
		Return string
	}{users, loginReturnPath(r)}
	if err := devLoginTemplate.Execute(&buf, data); err != nil {
		return "", errors.Wrap(err, "error rendering dev login form")
	}
	return template.HTML(buf.String()), nil
}

func (l DevLogin) Authenticate(r *http.Request) (int64, error) {
	if err := r.ParseForm(); err != nil {
		return 0, errors.Wrap(err, "error parsing form")
	}
	id, err := strconv.ParseInt(r.PostForm.Get("user_id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid user_id")
	}
	return id, nil
}

// LoginConfig is the configuration ChooseLoginMethod picks a LoginMethod from.
type LoginConfig struct {
	// Method is "telegram" (the default if empty) or "dev".
	Method string
	// Environment is the raw ENVIRONMENT setting, empty if it wasn't set. Dev
	// login is only allowed when this is explicitly "development".
	Environment string

	BotToken string
	// Keys verifies Telegram's ID tokens.
	Keys  KeySet
	Clock Clock
	Users UserLister
}

// ChooseLoginMethod picks the login method to use. Anything missing or
// misconfigured is an error and never falls through to DevLogin.
func ChooseLoginMethod(c LoginConfig) (LoginMethod, error) {
	switch c.Method {
	case "", "telegram":
		idStr, _, _ := strings.Cut(c.BotToken, ":")
		clientID, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil || clientID <= 0 {
			return nil, errors.New("TELEGRAM_BOT_TOKEN must look like <bot id>:<secret> to use telegram login")
		}
		return TelegramLogin{
			ClientID: clientID,
			Keys:     c.Keys,
			Nonces:   NewNonces(c.BotToken, c.Clock),
			Clock:    c.Clock,
		}, nil
	case "dev":
		if c.Environment != "development" {
			return nil, errors.New(`RECAP_LOGIN=dev requires ENVIRONMENT to be explicitly set to "development"`)
		}
		return DevLogin{Users: c.Users}, nil
	default:
		return nil, errors.Errorf("unknown RECAP_LOGIN %q", c.Method)
	}
}
