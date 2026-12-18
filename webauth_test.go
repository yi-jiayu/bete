package bete

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fixedClock struct{ t time.Time }

func (c *fixedClock) Now() time.Time { return c.t }

type staticKeySet map[string]jose.JSONWebKey

func (s staticKeySet) Key(_ context.Context, kid string) (jose.JSONWebKey, error) {
	if k, ok := s[kid]; ok {
		return k, nil
	}
	return jose.JSONWebKey{}, fmt.Errorf("unknown key id %q", kid)
}

// tokenSigner signs ID tokens the way Telegram does.
type tokenSigner struct {
	key *rsa.PrivateKey
	kid string
}

func newTokenSigner(t *testing.T, kid string) tokenSigner {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	return tokenSigner{key: key, kid: kid}
}

func (s tokenSigner) keys() staticKeySet {
	return staticKeySet{s.kid: {Key: &s.key.PublicKey, KeyID: s.kid, Algorithm: "RS256", Use: "sig"}}
}

func (s tokenSigner) sign(t *testing.T, alg jose.SignatureAlgorithm, key any, claims map[string]any) string {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: alg, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", s.kid))
	require.NoError(t, err)
	payload, err := json.Marshal(claims)
	require.NoError(t, err)
	obj, err := signer.Sign(payload)
	require.NoError(t, err)
	token, err := obj.CompactSerialize()
	require.NoError(t, err)
	return token
}

func (s tokenSigner) token(t *testing.T, claims map[string]any) string {
	return s.sign(t, jose.RS256, s.key, claims)
}

func validClaims(now time.Time) map[string]any {
	return map[string]any{
		"iss":   "https://oauth.telegram.org",
		"aud":   "123456",
		"sub":   "opaque",
		"iat":   now.Add(-time.Minute).Unix(),
		"exp":   now.Add(time.Hour).Unix(),
		"id":    100710735,
		"nonce": "n1",
	}
}

func TestVerifyTelegramIDToken(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	signer := newTokenSigner(t, "k1")
	nonceOK := func(n string) error {
		if n != "n1" {
			return errors.New("bad nonce")
		}
		return nil
	}
	verify := func(token string) (int64, error) {
		return VerifyTelegramIDToken(ctx, token, signer.keys(), "123456", now, nonceOK)
	}
	with := func(f func(map[string]any)) string {
		c := validClaims(now)
		f(c)
		return signer.token(t, c)
	}

	t.Run("valid", func(t *testing.T) {
		id, err := verify(signer.token(t, validClaims(now)))
		assert.NoError(t, err)
		assert.Equal(t, int64(100710735), id)
	})
	t.Run("audience array", func(t *testing.T) {
		id, err := verify(with(func(c map[string]any) { c["aud"] = []string{"other", "123456"} }))
		assert.NoError(t, err)
		assert.Equal(t, int64(100710735), id)
	})
	rejected := map[string]string{
		"wrong issuer":     with(func(c map[string]any) { c["iss"] = "https://evil.example" }),
		"wrong audience":   with(func(c map[string]any) { c["aud"] = "999" }),
		"expired":          with(func(c map[string]any) { c["exp"] = now.Add(-time.Second).Unix() }),
		"issued in future": with(func(c map[string]any) { c["iat"] = now.Add(time.Hour).Unix() }),
		"missing id":       with(func(c map[string]any) { delete(c, "id") }),
		"zero id":          with(func(c map[string]any) { c["id"] = 0 }),
		"bad nonce":        with(func(c map[string]any) { c["nonce"] = "other" }),
		"missing nonce":    with(func(c map[string]any) { delete(c, "nonce") }),
		"unknown kid":      newTokenSignerWithKID(t, "k2").token(t, validClaims(now)),
		"other key":        tokenSigner{key: newTokenSigner(t, "k1").key, kid: "k1"}.token(t, validClaims(now)),
		"hs256":            signer.sign(t, jose.HS256, []byte("0123456789abcdef0123456789abcdef"), validClaims(now)),
		"garbage":          "not.a.token",
		"empty":            "",
	}
	for name, token := range rejected {
		t.Run("rejects "+name, func(t *testing.T) {
			_, err := verify(token)
			assert.Error(t, err)
		})
	}
	t.Run("rejects tampered payload", func(t *testing.T) {
		parts := strings.Split(signer.token(t, validClaims(now)), ".")
		forged := validClaims(now)
		forged["id"] = 1
		raw, _ := json.Marshal(forged)
		parts[1] = base64.RawURLEncoding.EncodeToString(raw)
		_, err := verify(strings.Join(parts, "."))
		assert.Error(t, err)
	})
}

func newTokenSignerWithKID(t *testing.T, kid string) tokenSigner { return newTokenSigner(t, kid) }

func TestNonces(t *testing.T) {
	clock := &fixedClock{t: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	n := NewNonces("token", clock)
	nonce := n.Issue()
	assert.NoError(t, n.Check(nonce))
	assert.NotEmpty(t, nonce)
	assert.Error(t, n.Check(""))
	assert.Error(t, n.Check("123.sig"))
	assert.Error(t, NewNonces("other", clock).Check(nonce), "signed with another token")
	clock.t = clock.t.Add(11 * time.Minute)
	assert.Error(t, n.Check(nonce), "expired")
}

func TestHTTPKeySet(t *testing.T) {
	signer := newTokenSigner(t, "k1")
	other := newTokenSigner(t, "k2")
	served := signer.keys()
	var fetches int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches++
		set := jose.JSONWebKeySet{}
		for _, k := range served {
			set.Keys = append(set.Keys, k)
		}
		json.NewEncoder(w).Encode(set)
	}))
	defer srv.Close()
	clock := &fixedClock{t: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	ks := &HTTPKeySet{URL: srv.URL, Client: srv.Client(), Clock: clock, TTL: time.Hour, MinRefetch: time.Minute}
	ctx := context.Background()

	_, err := ks.Key(ctx, "k1")
	require.NoError(t, err)
	_, err = ks.Key(ctx, "k1")
	require.NoError(t, err)
	assert.Equal(t, 1, fetches, "cached")

	_, err = ks.Key(ctx, "k2")
	assert.Error(t, err)
	assert.Equal(t, 1, fetches, "unknown kid within MinRefetch doesn't refetch")

	served["k2"] = other.keys()["k2"]
	clock.t = clock.t.Add(2 * time.Minute)
	_, err = ks.Key(ctx, "k2")
	assert.NoError(t, err)
	assert.Equal(t, 2, fetches, "unknown kid refetches once MinRefetch has passed")

	clock.t = clock.t.Add(2 * time.Hour)
	_, err = ks.Key(ctx, "k1")
	assert.NoError(t, err)
	assert.Equal(t, 3, fetches, "refetched after TTL")
}

func TestSessions(t *testing.T) {
	clock := &fixedClock{t: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	s := NewSessions("token", true, clock)

	issue := func(s Sessions, id int64) *http.Cookie {
		w := httptest.NewRecorder()
		s.Issue(w, id)
		return w.Result().Cookies()[0]
	}
	request := func(c *http.Cookie) *http.Request {
		r := httptest.NewRequest("GET", "/recap", nil)
		r.AddCookie(c)
		return r
	}

	t.Run("round trip", func(t *testing.T) {
		c := issue(s, 100710735)
		assert.True(t, c.HttpOnly)
		assert.True(t, c.Secure)
		id, ok := s.UserID(request(c))
		assert.True(t, ok)
		assert.Equal(t, int64(100710735), id)
	})
	t.Run("no cookie", func(t *testing.T) {
		_, ok := s.UserID(httptest.NewRequest("GET", "/recap", nil))
		assert.False(t, ok)
	})
	t.Run("tampered payload", func(t *testing.T) {
		c := issue(s, 100710735)
		other := issue(s, 42)
		payload, _, _ := strings.Cut(other.Value, ".")
		_, sig, _ := strings.Cut(c.Value, ".")
		c.Value = payload + "." + sig
		_, ok := s.UserID(request(c))
		assert.False(t, ok)
	})
	t.Run("signed with another key", func(t *testing.T) {
		c := issue(NewSessions("other token", true, clock), 100710735)
		_, ok := s.UserID(request(c))
		assert.False(t, ok)
	})
	t.Run("expired", func(t *testing.T) {
		c := issue(s, 100710735)
		clock.t = clock.t.Add(s.TTL + time.Second)
		defer func() { clock.t = clock.t.Add(-s.TTL - time.Second) }()
		_, ok := s.UserID(request(c))
		assert.False(t, ok)
	})
	t.Run("clear", func(t *testing.T) {
		w := httptest.NewRecorder()
		s.Clear(w)
		assert.Equal(t, -1, w.Result().Cookies()[0].MaxAge)
	})
}

func TestHTTPKeySet_SkipsUnsupportedKeys(t *testing.T) {
	signer := newTokenSigner(t, "k1")
	good, err := json.Marshal(signer.keys()["k1"])
	require.NoError(t, err)
	unsupported := `{"kty":"EC","crv":"secp256k1","kid":"k2","alg":"ES256K","x":"AQ","y":"AQ"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"keys":[%s,%s]}`, unsupported, good)
	}))
	defer srv.Close()
	ks := &HTTPKeySet{URL: srv.URL, Client: srv.Client(), Clock: &fixedClock{t: time.Now()}, TTL: time.Hour, MinRefetch: time.Minute}

	_, err = ks.Key(context.Background(), "k1")
	assert.NoError(t, err)
	_, err = ks.Key(context.Background(), "k2")
	assert.Error(t, err)
}
