package bete

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/pkg/errors"
)

const (
	telegramIssuer  = "https://oauth.telegram.org"
	telegramJWKSURL = "https://oauth.telegram.org/.well-known/jwks.json"
	idTokenSkew     = time.Minute
)

// KeySet looks up the public keys Telegram signs ID tokens with.
type KeySet interface {
	Key(ctx context.Context, kid string) (jose.JSONWebKey, error)
}

// HTTPKeySet fetches a JWKS document and caches it. An unknown key ID triggers a
// refetch, but never more than once per MinRefetch.
type HTTPKeySet struct {
	URL        string
	Client     *http.Client
	Clock      Clock
	TTL        time.Duration
	MinRefetch time.Duration

	mu        sync.Mutex
	keys      map[string]jose.JSONWebKey
	fetchedAt time.Time
}

func NewTelegramKeySet(clock Clock) *HTTPKeySet {
	return &HTTPKeySet{
		URL:        telegramJWKSURL,
		Client:     &http.Client{Timeout: 10 * time.Second},
		Clock:      clock,
		TTL:        time.Hour,
		MinRefetch: time.Minute,
	}
}

func (k *HTTPKeySet) Key(ctx context.Context, kid string) (jose.JSONWebKey, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := k.Clock.Now()
	age := now.Sub(k.fetchedAt)
	if key, ok := k.keys[kid]; ok && age < k.TTL {
		return key, nil
	}
	if k.keys == nil || age >= k.MinRefetch {
		if err := k.fetch(ctx, now); err != nil {
			return jose.JSONWebKey{}, err
		}
	}
	if key, ok := k.keys[kid]; ok {
		return key, nil
	}
	return jose.JSONWebKey{}, errors.Errorf("unknown key id %q", kid)
}

func (k *HTTPKeySet) fetch(ctx context.Context, now time.Time) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.URL, nil)
	if err != nil {
		return errors.Wrap(err, "error creating jwks request")
	}
	resp, err := k.Client.Do(req)
	if err != nil {
		return errors.Wrap(err, "error fetching jwks")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.Errorf("fetching jwks: unexpected status %d", resp.StatusCode)
	}
	// Telegram's JWKS can hold keys of types go-jose doesn't support, such as
	// secp256k1. Decoding the whole set would fail on them, so skip those keys.
	var set struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&set); err != nil {
		return errors.Wrap(err, "error decoding jwks")
	}
	keys := make(map[string]jose.JSONWebKey, len(set.Keys))
	for _, raw := range set.Keys {
		var key jose.JSONWebKey
		if err := json.Unmarshal(raw, &key); err != nil {
			continue
		}
		keys[key.KeyID] = key
	}
	k.keys = keys
	k.fetchedAt = now
	return nil
}

type idTokenClaims struct {
	Issuer   string      `json:"iss"`
	Audience audience    `json:"aud"`
	Expiry   int64       `json:"exp"`
	IssuedAt int64       `json:"iat"`
	Nonce    string      `json:"nonce"`
	ID       json.Number `json:"id"`
}

// audience is a JWT "aud" claim, which is either a string or an array of strings.
type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		*a = audience{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return err
	}
	*a = many
	return nil
}

// VerifyTelegramIDToken checks an ID token from Telegram's login
// (https://core.telegram.org/bots/telegram-login) and returns the Telegram user ID
// it proves. The token must be signed by one of keys, issued to clientID, unexpired,
// and carry a nonce that checkNonce accepts.
func VerifyTelegramIDToken(ctx context.Context, token string, keys KeySet, clientID string, now time.Time, checkNonce func(string) error) (int64, error) {
	jws, err := jose.ParseSigned(token, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		return 0, errors.Wrap(err, "invalid id_token")
	}
	if len(jws.Signatures) != 1 {
		return 0, errors.New("invalid id_token: expected one signature")
	}
	key, err := keys.Key(ctx, jws.Signatures[0].Header.KeyID)
	if err != nil {
		return 0, err
	}
	payload, err := jws.Verify(key)
	if err != nil {
		return 0, errors.Wrap(err, "invalid id_token signature")
	}
	var c idTokenClaims
	if err := json.Unmarshal(payload, &c); err != nil {
		return 0, errors.Wrap(err, "invalid id_token claims")
	}
	if c.Issuer != telegramIssuer {
		return 0, errors.New("wrong issuer")
	}
	if !slices.Contains(c.Audience, clientID) {
		return 0, errors.New("wrong audience")
	}
	if !now.Before(time.Unix(c.Expiry, 0)) {
		return 0, errors.New("id_token expired")
	}
	if time.Unix(c.IssuedAt, 0).After(now.Add(idTokenSkew)) {
		return 0, errors.New("id_token issued in the future")
	}
	if err := checkNonce(c.Nonce); err != nil {
		return 0, err
	}
	id, err := c.ID.Int64()
	if err != nil || id <= 0 {
		return 0, errors.New("invalid id")
	}
	return id, nil
}

// sessionCookieName was "bete_recap", scoped to /recap, before the session covered the whole site. Old cookies
// of that name are never read and expire on their own.
const sessionCookieName = "bete_session"

// Sessions issues and reads signed session cookies holding a Telegram user ID.
type Sessions struct {
	// Key signs the cookies.
	Key []byte
	// Secure sets the cookie's Secure flag. It should be true except for local
	// development over plain http.
	Secure bool
	TTL    time.Duration
	Clock  Clock
}

// NewSessions derives a signing key from the bot token, so no extra secret needs to be configured.
func NewSessions(botToken string, secure bool, clock Clock) Sessions {
	root := sha256.Sum256([]byte(botToken))
	mac := hmac.New(sha256.New, root[:])
	mac.Write([]byte("bete-recap-session"))
	return Sessions{Key: mac.Sum(nil), Secure: secure, TTL: 30 * 24 * time.Hour, Clock: clock}
}

func (s Sessions) sign(payload string) string {
	mac := hmac.New(sha256.New, s.Key)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// Issue sets a session cookie for userID.
func (s Sessions) Issue(w http.ResponseWriter, userID int64) {
	expires := s.Clock.Now().Add(s.TTL)
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d|%d", userID, expires.Unix())))
	http.SetCookie(w, s.cookie(payload+"."+s.sign(payload), expires))
}

// UserID returns the user ID in the request's session cookie, if it has a valid, unexpired one.
func (s Sessions) UserID(r *http.Request) (int64, bool) {
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return 0, false
	}
	payload, sig, ok := strings.Cut(c.Value, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(s.sign(payload))) {
		return 0, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return 0, false
	}
	idStr, expStr, ok := strings.Cut(string(raw), "|")
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || !s.Clock.Now().Before(time.Unix(exp, 0)) {
		return 0, false
	}
	return id, true
}

// Clear removes the session cookie.
func (s Sessions) Clear(w http.ResponseWriter) {
	c := s.cookie("", time.Unix(0, 0))
	c.MaxAge = -1
	http.SetCookie(w, c)
}

func (s Sessions) cookie(value string, expires time.Time) *http.Cookie {
	return &http.Cookie{
		Name:     sessionCookieName,
		Value:    value,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   s.Secure,
		SameSite: http.SameSiteLaxMode,
	}
}

// Nonces issues and checks stateless login nonces: an expiry signed with a key.
type Nonces struct {
	Key   []byte
	TTL   time.Duration
	Clock Clock
}

// NewNonces derives a signing key from the bot token, so no extra secret needs to be configured.
func NewNonces(botToken string, clock Clock) Nonces {
	root := sha256.Sum256([]byte(botToken))
	mac := hmac.New(sha256.New, root[:])
	mac.Write([]byte("bete-recap-nonce"))
	return Nonces{Key: mac.Sum(nil), TTL: 10 * time.Minute, Clock: clock}
}

func (n Nonces) sign(payload string) string {
	mac := hmac.New(sha256.New, n.Key)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// Issue returns a nonce that Check accepts until the TTL has passed.
func (n Nonces) Issue() string {
	payload := strconv.FormatInt(n.Clock.Now().Add(n.TTL).Unix(), 10)
	return payload + "." + n.sign(payload)
}

// Check reports whether nonce was issued by Issue and hasn't expired.
func (n Nonces) Check(nonce string) error {
	payload, sig, ok := strings.Cut(nonce, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(n.sign(payload))) {
		return errors.New("invalid nonce")
	}
	exp, err := strconv.ParseInt(payload, 10, 64)
	if err != nil || !n.Clock.Now().Before(time.Unix(exp, 0)) {
		return errors.New("nonce expired")
	}
	return nil
}
