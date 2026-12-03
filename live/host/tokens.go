package host

import (
	"fmt"
	"slices"
	"time"
)

// Bearer tokens (vuka-lang/web#188): under the "identity" capability a
// request's Authorization: Bearer signs it in, as a Go app's auth module
// reads it — an opaque token the engine issued, or a JWT another service
// issued, verified with the app's [jwt] table. A credential that doesn't
// verify is a 401, never an anonymous request.

// TokenPrefix starts every opaque token the engine issues (auth.TokenPrefix),
// so a leaked one is recognisable.
const TokenPrefix = "vka_"

// DefaultTokenTTL is how long an issued token lasts without identity.token_ttl
// or issue_token's ttl: auth.Config.TokenTTL's default, 30 days.
const DefaultTokenTTL = 30 * 24 * time.Hour

// TokenTTLDuration is identity.token_ttl parsed, DefaultTokenTTL when absent.
func (c *IdentityConfig) TokenTTLDuration() (time.Duration, error) {
	if c == nil || c.TokenTTL == "" {
		return DefaultTokenTTL, nil
	}
	d, err := time.ParseDuration(c.TokenTTL)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("identity.token_ttl: %q isn't a positive duration (\"720h\")", c.TokenTTL)
	}
	return d, nil
}

// IssueTokenRequest is issue_token's params (host → engine): a bearer
// token for the user User, Name saying what it is for ("cli", "mobile"),
// lasting TTL (a Go duration; identity.token_ttl when absent) — auth's
// Auth.Issue. The engine keeps only the token's SHA-256.
type IssueTokenRequest struct {
	User string `json:"user"`
	Name string `json:"name,omitempty"`
	TTL  string `json:"ttl,omitempty"`
}

// IssueTokenResult is issue_token's result: the token, shown this once,
// and when it expires (RFC 3339, and seconds from now as OAuth 2's
// expires_in).
type IssueTokenResult struct {
	Token     string `json:"token"`
	Expires   string `json:"expires"`
	ExpiresIn int64  `json:"expires_in"`
}

// RevokeTokenRequest is revoke_token's params (host → engine): requests
// carrying Token are refused from now on, and the live pages signed in
// with it close (auth's Revoke). A token the engine doesn't know is not
// an error; a value that isn't one of its tokens is bad_params.
type RevokeTokenRequest struct {
	Token string `json:"token"`
}

// RevokeUserRequest is revoke_user's params (host → engine): every
// sign-in of the user ID ends — its sessions and tokens deleted, JWTs
// issued before now refused by this engine, its cached copy dropped and
// its live pages closed (auth's RevokeUser).
type RevokeUserRequest struct {
	ID string `json:"id"`
}

// JWTSection is the configuration table holding how the engine verifies
// JWTs (auth.JWT), its keys auth.JWT's fields: key (HS256's secret, at
// least 32 bytes) or public_key (RS256's, a PEM block or a PEM file's path) — one of them, which also
// pins the algorithm a token must name — and issuer, audience and
// leeway (a minute when absent or zero). A manifest whose config
// declares it makes JWTs sign requests in; without it a JWT is refused.
const JWTSection = "jwt"

// JWTFields are the kinds of the [jwt] table's keys, as a manifest
// declares them.
var JWTFields = map[string]string{
	"key": "string", "public_key": "string", "issuer": "string", "audience": "string", "leeway": "duration",
}

// JWTDeclared reports whether m's config declares the [jwt] table.
func (m *Manifest) JWTDeclared() bool {
	return slices.ContainsFunc(m.Config, func(s ConfigSection) bool { return s.Section == JWTSection })
}

// checkTokens checks identity.token_ttl and a declared [jwt] table: only
// JWTFields, with their kinds.
func (m *Manifest) checkTokens() error {
	if _, err := m.Identity.TokenTTLDuration(); err != nil {
		return err
	}
	i := slices.IndexFunc(m.Config, func(s ConfigSection) bool { return s.Section == JWTSection })
	if i < 0 {
		return nil
	}
	for k, kind := range m.Config[i].Fields {
		want, ok := JWTFields[k]
		if !ok {
			return fmt.Errorf("config [%s]: %s isn't one of its keys (key, public_key, issuer, audience, leeway)", JWTSection, k)
		}
		if kind != want {
			return fmt.Errorf("config [%s]: %s is declared %q, not %q", JWTSection, k, kind, want)
		}
	}
	return nil
}
