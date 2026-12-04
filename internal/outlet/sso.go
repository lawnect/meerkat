package outlet

import (
	"cmp"
	"container/list"
	"context"
	"crypto/subtle"
	"errors"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/lawnect/meerkat/internal/control"
)

const (
	// ssoCookie holds the state of a sign-in in flight. Like the session
	// cookie it carries the __Host- prefix, which requires Path=/.
	ssoCookie = "__Host-meerkat_sso"
	// ssoIDTokenCookie keeps the ID token of a single sign-on session for
	// logout: the provider ends its own session only for a request that
	// presents it (id_token_hint). It carries the __Host- prefix too, so an
	// app on a sibling hostname cannot plant a token of its choosing.
	ssoIDTokenCookie = "__Host-meerkat_sso_id_token"
	// legacySSOIDTokenCookie is what it was called, for Path=/api/v1/session,
	// before the prefix. It is never read, only cleared.
	legacySSOIDTokenCookie = "meerkat_sso_id_token"
	maxIDTokenCookie       = 3800
	ssoPath                = "/api/v1/session/sso"
	ssoCallbackPath        = ssoPath + "/callback"
	ssoStateTTL            = 10 * time.Minute
	// maxSSOPending bounds the sign-ins in flight; maxSSOPerClient keeps
	// one address from holding more than a few of them.
	maxSSOPending   = 8192
	maxSSOPerClient = 3
	// ssoDiscoveryRetry spaces discovery attempts after one failed.
	ssoDiscoveryRetry = 10 * time.Second
	// ssoProviderTTL bounds how long discovery is trusted; keys are refreshed
	// by go-oidc on their own when a token names an unknown one.
	ssoProviderTTL = time.Hour
)

// ssoPending is a sign-in sent to the provider and not yet returned.
type ssoPending struct {
	nonce, verifier, returnTo string
	host                      string // the protected address an access sign-in returns to
	bind                      string // Hash of that browser's accessBindCookie
	browser                   string // Hash of that browser's accessStateCookie
	client                    string // clientKey of the address that started it
	expires                   time.Time
}

type ssoProvider struct {
	issuer   string
	provider *oidc.Provider
	fetched  time.Time
}

// ssoState holds sign-ins in flight, keyed by the hash of their state, and
// the last discovered provider. Both live in memory: a restart only asks
// people to start signing in again. Sign-ins all last ssoStateTTL, so they
// expire in the order they were put: order and each client's list keep
// that order, so that putting and taking one never looks through the rest.
type ssoState struct {
	mu      sync.Mutex
	pending map[string]*ssoEntry
	order   list.List
	clients map[string]*list.List
	// perClient is how many sign-ins one client address may have in
	// flight, zero being maxSSOPerClient, and capacity how many all may,
	// zero being maxSSOPending. With keep, a client at perClient is refused
	// instead of losing its oldest: many people share an office address.
	perClient, capacity int
	keep                bool
	provider            *ssoProvider
	// discovering serializes discovery, so a burst of starts makes one
	// request to the provider; failedAt delays the next after a failure.
	discovering sync.Mutex
	failedAt    time.Time
	failure     error
	failedFor   string // the issuer failure is for
}

// ssoEntry is a sign-in in flight, with its places in ssoState's lists.
type ssoEntry struct {
	key             string
	p               ssoPending
	inOrder, inMine *list.Element
}

// put admits a sign-in, or reports false when there is no room. An address
// with perClient sign-ins in flight replaces its own oldest; sign-ins
// of others that have not expired are never evicted, so a flood of starts
// cannot cancel an administrator's sign-in in progress.
func (st *ssoState) put(state string, p ssoPending, now time.Time) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.pending == nil {
		st.pending, st.clients = map[string]*ssoEntry{}, map[string]*list.List{}
	}
	for first := st.order.Front(); first != nil && !now.Before(first.Value.(*ssoEntry).p.expires); first = st.order.Front() {
		st.remove(first.Value.(*ssoEntry))
	}
	if mine := st.clients[p.client]; mine != nil && mine.Len() >= cmp.Or(st.perClient, maxSSOPerClient) {
		if st.keep {
			return false
		}
		st.remove(mine.Front().Value.(*ssoEntry))
	} else if len(st.pending) >= cmp.Or(st.capacity, maxSSOPending) {
		return false
	}
	// One put after another whose clock was read later, by the moments
	// between reading it and taking the lock, lasts as long, keeping order.
	if last := st.order.Back(); last != nil && last.Value.(*ssoEntry).p.expires.After(p.expires) {
		p.expires = last.Value.(*ssoEntry).p.expires
	}
	entry := &ssoEntry{key: Hash(state), p: p}
	if same, ok := st.pending[entry.key]; ok {
		st.remove(same)
	}
	mine := st.clients[p.client]
	if mine == nil {
		mine = list.New()
		st.clients[p.client] = mine
	}
	entry.inOrder, entry.inMine = st.order.PushBack(entry), mine.PushBack(entry)
	st.pending[entry.key] = entry
	return true
}

// take removes the sign-in for state and returns it if it has not expired.
func (st *ssoState) take(state string, now time.Time) (ssoPending, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	entry, ok := st.pending[Hash(state)]
	if !ok {
		return ssoPending{}, false
	}
	st.remove(entry)
	return entry.p, now.Before(entry.p.expires)
}

// remove drops a sign-in from the table and its lists; st.mu is held.
func (st *ssoState) remove(entry *ssoEntry) {
	delete(st.pending, entry.key)
	st.order.Remove(entry.inOrder)
	mine := st.clients[entry.p.client]
	if mine.Remove(entry.inMine); mine.Len() == 0 {
		delete(st.clients, entry.p.client)
	}
}

// oidcClient talks to the OpenID provider: with a timeout, and following
// redirects only to https addresses, so an issuer cannot bounce the
// Outlet's requests to plain-HTTP services on its network.
var oidcClient = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
	if len(via) >= 3 || r.URL.Scheme != "https" {
		return http.ErrUseLastResponse
	}
	return nil
}}

// oidcContext makes go-oidc and oauth2 use the Outlet's client for
// discovery, keys and the token exchange.
func (s *Store) oidcContext(ctx context.Context) context.Context {
	client := s.ssoHTTP
	if client == nil {
		client = oidcClient
	}
	return oidc.ClientContext(ctx, client)
}

// discover returns the administrators' provider for issuer, fetching its
// configuration when the issuer changed or the cached one is old.
func (s *Store) discover(ctx context.Context, issuer string) (*oidc.Provider, error) {
	return s.discoverWith(&s.sso, issuer)
}

// discoverWith is discover with the cache of one sign-in flow: the
// administrators' or access protection's.
func (s *Store) discoverWith(st *ssoState, issuer string) (*oidc.Provider, error) {
	cached := func() *oidc.Provider {
		st.mu.Lock()
		defer st.mu.Unlock()
		if p := st.provider; p != nil && p.issuer == issuer && s.now().Sub(p.fetched) < ssoProviderTTL {
			return p.provider
		}
		return nil
	}
	if provider := cached(); provider != nil {
		return provider, nil
	}
	st.discovering.Lock()
	defer st.discovering.Unlock()
	// Another request may have fetched it while this one waited.
	if provider := cached(); provider != nil {
		return provider, nil
	}
	// A failure delays retries of its own issuer, not one just set instead.
	if st.failure != nil && st.failedFor == issuer && s.now().Sub(st.failedAt) < ssoDiscoveryRetry {
		return nil, st.failure
	}
	// The provider keeps this context for fetching keys later, so it must
	// not be the request's.
	provider, err := oidc.NewProvider(s.oidcContext(context.Background()), issuer)
	if err != nil {
		st.failure, st.failedAt, st.failedFor = err, s.now(), issuer
		return nil, err
	}
	st.failure = nil
	st.mu.Lock()
	st.provider = &ssoProvider{issuer: issuer, provider: provider, fetched: s.now()}
	st.mu.Unlock()
	return provider, nil
}

// ssoRedirectURI is the callback registered at the provider. It is built
// from the management hostname, never from the request's Host header.
func (s *Store) ssoRedirectURI(ctx context.Context) (string, error) {
	routing, err := s.control.Routing(ctx)
	if err != nil {
		return "", err
	}
	if routing.Outlet.AdminHostname == "" {
		return "", errors.New("no management hostname")
	}
	return "https://" + routing.Outlet.AdminHostname + ssoCallbackPath, nil
}

// ssoPostLogoutURI is where the provider returns the browser after logging
// it out: the sign-in page of the management host.
func (s *Store) ssoPostLogoutURI(ctx context.Context) (string, error) {
	redirect, err := s.ssoRedirectURI(ctx)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(redirect, ssoCallbackPath) + "/", nil
}

// clearSSOIDToken expires the ID token cookie, and the one an earlier release
// set under the plain name, so an upgrade doesn't strand it.
func clearSSOIDToken(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: ssoIDTokenCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	clearLegacySSOIDToken(w)
}

func clearLegacySSOIDToken(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: legacySSOIDTokenCookie, Value: "", Path: "/api/v1/session", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
}

// hasSSOIDToken reports whether the request carries an ID token cookie under
// either name.
func hasSSOIDToken(r *http.Request) bool {
	for _, name := range []string{ssoIDTokenCookie, legacySSOIDTokenCookie} {
		if _, err := r.Cookie(name); err == nil {
			return true
		}
	}
	return false
}

// ssoLogoutURL is the provider's logout address for a session that single
// sign-on started, or "" when there is none to end there.
func (s *Store) ssoLogoutURL(r *http.Request) string {
	cookie, err := r.Cookie(ssoIDTokenCookie)
	if err != nil || cookie.Value == "" || s.control == nil {
		return ""
	}
	if _, public := requestOrigin(r); !public {
		return ""
	}
	settings, err := s.control.SSO(r.Context())
	if err != nil || !settings.Enabled {
		return ""
	}
	provider, err := s.discover(r.Context(), settings.Issuer)
	if err != nil {
		return ""
	}
	var claims struct {
		EndSession string `json:"end_session_endpoint"`
	}
	if provider.Claims(&claims) != nil {
		return ""
	}
	endpoint, err := url.Parse(claims.EndSession)
	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" {
		return ""
	}
	postLogout, err := s.ssoPostLogoutURI(r.Context())
	if err != nil {
		return ""
	}
	query := endpoint.Query()
	query.Set("client_id", settings.ClientID)
	query.Set("id_token_hint", cookie.Value)
	query.Set("post_logout_redirect_uri", postLogout)
	endpoint.RawQuery = query.Encode()
	return endpoint.String()
}

func oauthConfig(settings control.SSO, provider *oidc.Provider, redirectURI string) *oauth2.Config {
	return &oauth2.Config{ClientID: settings.ClientID, ClientSecret: settings.ClientSecret, Endpoint: provider.Endpoint(), RedirectURL: redirectURI, Scopes: settings.Scopes}
}

// safeReturn is the in-app path to go back to after signing in. Anything
// that could leave the Outlet becomes "/".
func safeReturn(path string) string {
	if path == "" || len(path) > 256 || path[0] != '/' || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "\\?#\r\n\t") {
		return "/"
	}
	return path
}

// ssoFailed sends the browser back to the sign-in page with an error code
// the page knows how to show.
func ssoFailed(w http.ResponseWriter, r *http.Request, returnTo, code string) {
	http.Redirect(w, r, safeReturn(returnTo)+"?sso_error="+code, http.StatusSeeOther)
}

func (s *Store) ssoStart(w http.ResponseWriter, r *http.Request) {
	returnTo := safeReturn(r.URL.Query().Get("return"))
	if s.control == nil {
		ssoFailed(w, r, returnTo, "sso_unavailable")
		return
	}
	// The provider can only send people back to the public management host.
	// Before the first administrator exists, setup needs the bootstrap
	// token; single sign-on must not be another way to create one.
	_, public := requestOrigin(r)
	complete, _ := s.setupComplete(r)
	settings, err := s.control.SSO(r.Context())
	if err != nil || !settings.Enabled || !public || !complete {
		ssoFailed(w, r, returnTo, "sso_unavailable")
		return
	}
	if !s.allowLogin(w, r) {
		return
	}
	provider, err := s.discover(r.Context(), settings.Issuer)
	if err != nil {
		ssoFailed(w, r, returnTo, "provider_unreachable")
		return
	}
	redirectURI, err := s.ssoRedirectURI(r.Context())
	if err != nil {
		ssoFailed(w, r, returnTo, "sso_unavailable")
		return
	}
	state, nonce, verifier := Token(), Token(), oauth2.GenerateVerifier()
	now := s.now()
	ip, _ := requestOrigin(r)
	if !s.sso.put(state, ssoPending{nonce: nonce, verifier: verifier, returnTo: returnTo, client: clientKey(ip), expires: now.Add(ssoStateTTL)}, now) {
		ssoFailed(w, r, returnTo, "sso_busy")
		return
	}
	// Lax, not Strict: the provider sends the browser back with a top-level
	// navigation from its own site, and the state must come along.
	http.SetCookie(w, &http.Cookie{Name: ssoCookie, Value: state, Path: "/", MaxAge: int(ssoStateTTL.Seconds()), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, oauthConfig(settings, provider, redirectURI).AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), http.StatusFound)
}

// ssoClaims are the ID token claims the sign-in uses. Groups stay raw: the
// claim name is configurable and providers send a list or a single string.
type ssoClaims struct {
	Email         string `json:"email"`
	EmailVerified any    `json:"email_verified"`
}

func asciiOnly(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func claimStrings(value any) []string {
	switch v := value.(type) {
	case string:
		return []string{v}
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// ssoAllowed reports whether settings let this person in. Each list that is
// set must match: the email or its "@domain" is in AllowedUsers, and one of
// the groups is in AllowedGroups. With both set, a person needs both; with
// neither, nobody gets in.
func ssoAllowed(settings control.SSO, email string, groups []string) bool {
	if len(settings.AllowedUsers) == 0 && len(settings.AllowedGroups) == 0 {
		return false
	}
	if !ssoEmailListed(settings, email) {
		return false
	}
	if len(settings.AllowedGroups) != 0 && !slices.ContainsFunc(groups, func(group string) bool { return slices.Contains(settings.AllowedGroups, group) }) {
		return false
	}
	return true
}

// ssoEmailListed is the part of ssoAllowed that needs no provider: the email
// or its "@domain" is in AllowedUsers, or that list is not set.
func ssoEmailListed(settings control.SSO, email string) bool {
	if len(settings.AllowedUsers) == 0 {
		return true
	}
	_, domain, _ := strings.Cut(email, "@")
	return slices.ContainsFunc(settings.AllowedUsers, func(entry string) bool {
		return entry == email || (strings.HasPrefix(entry, "@") && entry[1:] == domain)
	})
}

// ssoStillListed reports whether the email and domain lists in force still
// name this administrator. Groups can't be read again without the provider,
// so with no such list, or single sign-on off, there is nothing to hold them
// to.
func (s *Store) ssoStillListed(ctx context.Context, email string) bool {
	settings, err := s.control.SSO(ctx)
	if err != nil || !settings.Enabled {
		return true
	}
	return ssoEmailListed(settings, strings.ToLower(email))
}

// endSSOSessions ends the sessions single sign-on may have started when
// changed settings no longer let their administrators in. An administrator is
// bound to the provider by their first sign-in, and a session doesn't say how
// it began, so every session of a bound administrator is meant, a password
// one too. Without the provider the groups can't be checked again: whenever
// the allowed groups, the provider or the groups claim change, or single
// sign-on goes off, all of them end, and the reasons say so. Otherwise only
// those the email and domain lists leave out end. The administrator making
// the change keeps their sessions: signed out by a mistyped group, nobody
// could sign in through the provider to correct it. It returns how many
// sessions ended and, when any administrator was affected, why.
func (s *Store) endSSOSessions(r *http.Request, before, after control.SSO) (ssoRevoked, error) {
	ctx := r.Context()
	actor, _ := s.sessionAdmin(r)
	bound, err := s.control.SSOBoundAdmins(ctx)
	if err != nil {
		return ssoRevoked{}, err
	}
	var reasons []string
	if before.Issuer != after.Issuer || before.ClientID != after.ClientID || before.GroupsClaim != after.GroupsClaim {
		reasons = append(reasons, "provider_changed")
	}
	if before.Enabled && !after.Enabled {
		reasons = append(reasons, "sso_disabled")
	}
	if !slices.Equal(slices.Sorted(slices.Values(before.AllowedGroups)), slices.Sorted(slices.Values(after.AllowedGroups))) {
		reasons = append(reasons, "allowed_groups_changed")
	}
	var ids []string
	for _, admin := range bound {
		if admin.ID == actor.ID {
			continue
		}
		if len(reasons) > 0 || (after.Enabled && !ssoEmailListed(after, strings.ToLower(admin.Email))) {
			ids = append(ids, admin.ID)
		}
	}
	if len(ids) == 0 {
		return ssoRevoked{}, nil
	}
	if len(reasons) == 0 {
		reasons = []string{"not_allowed"}
	}
	sessions, keys, err := s.control.RevokeAdminSessions(ctx, ids)
	// Even when revoking failed, the next request asks the database.
	s.sessions.revokeAdmins(ids)
	return ssoRevoked{sessions: sessions, keys: keys, reasons: reasons}, err
}

// ssoRevoked is what endSSOSessions ended: sessions, the MCP keys of the
// same administrators that still worked, and why.
type ssoRevoked struct {
	sessions, keys int
	reasons        []string
}

// ssoSessionsDetail adds what endSSOSessions did to an audit entry's detail,
// when it ended any session or key.
func ssoSessionsDetail(detail map[string]any, revoked ssoRevoked) map[string]any {
	if (revoked.sessions == 0 && revoked.keys == 0) || len(revoked.reasons) == 0 {
		return detail
	}
	if detail == nil {
		detail = map[string]any{}
	}
	detail["sessions_revoked"], detail["sessions_revoked_for"] = revoked.sessions, revoked.reasons
	if revoked.keys > 0 {
		detail["mcp_keys_revoked"] = revoked.keys
	}
	return detail
}

func (s *Store) ssoCallback(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	cookie, _ := r.Cookie(ssoCookie)
	http.SetCookie(w, &http.Cookie{Name: ssoCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	state := query.Get("state")
	// The state must come back in the cookie of the browser that started:
	// a callback link sent to someone else cannot sign them in.
	if s.control == nil || cookie == nil || state == "" || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(state)) != 1 {
		ssoFailed(w, r, "/", "invalid_state")
		return
	}
	pending, ok := s.sso.take(state, s.now())
	if !ok {
		ssoFailed(w, r, "/", "invalid_state")
		return
	}
	fail := func(code, reason, email string) {
		// Anyone with a provider account can fail here, so the rows share the
		// budget of what unauthenticated requests may add to the log.
		s.auditAnonymous(r, "session.login_failed", control.AuditEntry{ActorEmail: attemptedEmail(email), ResourceType: "admin", ResourceID: "unknown", Detail: map[string]any{"method": "sso", "reason": reason}})
		ssoFailed(w, r, pending.returnTo, code)
	}
	if query.Get("error") != "" {
		fail("provider_denied", "provider_error", "")
		return
	}
	settings, err := s.control.SSO(r.Context())
	if err != nil || !settings.Enabled {
		ssoFailed(w, r, pending.returnTo, "sso_unavailable")
		return
	}
	provider, err := s.discover(r.Context(), settings.Issuer)
	if err != nil {
		ssoFailed(w, r, pending.returnTo, "provider_unreachable")
		return
	}
	redirectURI, err := s.ssoRedirectURI(r.Context())
	if err != nil {
		ssoFailed(w, r, pending.returnTo, "sso_unavailable")
		return
	}
	ctx := s.oidcContext(r.Context())
	token, err := oauthConfig(settings, provider, redirectURI).Exchange(ctx, query.Get("code"), oauth2.VerifierOption(pending.verifier))
	if err != nil {
		fail("token_failed", "token_exchange", "")
		return
	}
	raw, _ := token.Extra("id_token").(string)
	// Verify checks the signature against the provider's keys, the issuer,
	// the audience and the expiry.
	idToken, err := provider.Verifier(&oidc.Config{ClientID: settings.ClientID}).Verify(ctx, raw)
	if err != nil || subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(pending.nonce)) != 1 {
		fail("token_failed", "invalid_token", "")
		return
	}
	var claims ssoClaims
	var all map[string]any
	if idToken.Claims(&claims) != nil || idToken.Claims(&all) != nil {
		fail("token_failed", "invalid_token", "")
		return
	}
	email := strings.TrimSpace(claims.Email)
	// Only an address the provider vouches for identifies an administrator:
	// email_verified must be true, not merely absent. Non-ASCII addresses are
	// refused, since case folding could map one onto another (İ to i).
	if claims.EmailVerified != true && claims.EmailVerified != "true" || !asciiOnly(email) || attemptedEmail(strings.ToLower(email)) == "" {
		fail("not_allowed", "unverified_email", attemptedEmail(strings.ToLower(email)))
		return
	}
	email = strings.ToLower(email)
	if !ssoAllowed(settings, email, claimStrings(all[settings.GroupsClaim])) {
		fail("not_allowed", "not_allowed", email)
		return
	}
	admin, err := s.control.SSOAdmin(r.Context(), idToken.Issuer, idToken.Subject, email)
	if errors.Is(err, control.ErrSSOIdentityMismatch) {
		fail("not_allowed", "identity_mismatch", email)
		return
	}
	if err != nil {
		ssoFailed(w, r, pending.returnTo, "sso_unavailable")
		return
	}
	session, ok := s.startLogin(w, r, admin, map[string]any{"method": "sso"})
	if !ok {
		return
	}
	if len(raw) <= maxIDTokenCookie {
		// Path=/ is what the __Host- prefix requires.
		http.SetCookie(w, &http.Cookie{Name: ssoIDTokenCookie, Value: raw, Path: "/", Expires: session.ExpiresAt, MaxAge: int(time.Until(session.ExpiresAt).Seconds()), HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	}
	if _, err := r.Cookie(legacySSOIDTokenCookie); err == nil {
		clearLegacySSOIDToken(w)
	}
	// The session cookie is SameSite=Strict, and this response ends a
	// navigation that began on the provider's site, so a redirect from here
	// would arrive without it. A page that moves on by itself starts a fresh,
	// same-site navigation instead.
	target := html.EscapeString(pending.returnTo)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><meta http-equiv="refresh" content="0;url=` + target + `"><title>Meerkat</title><a href="` + target + `">Continue</a>`))
}

// ssoView is the SSO settings as the admin API shows them: never the secret.
type ssoView struct {
	control.SSO
	ClientSecret    string `json:"client_secret,omitempty"`
	SecretSet       bool   `json:"client_secret_set"`
	SecretHint      string `json:"client_secret_hint"`
	RedirectURI     string `json:"redirect_uri"`
	PostLogoutURI   string `json:"post_logout_redirect_uri"`
	AvailableAtHost bool   `json:"available"`
	// Source is where the settings come from: "database", "environment" or
	// "default"; Environment says whether the environment gives settings,
	// which resetting the saved ones falls back to.
	Source      string `json:"source"`
	Environment bool   `json:"environment"`
}

func (s *Store) ssoSettingsView(ctx context.Context, settings control.SSO) ssoView {
	view := ssoView{SSO: settings, SecretSet: settings.ClientSecret != "", SecretHint: settings.SecretHint()}
	view.Environment, _ = s.control.EnvironmentSets()
	view.Source, _ = s.control.SSOSource(ctx)
	view.SSO.ClientSecret = ""
	if uri, err := s.ssoRedirectURI(ctx); err == nil {
		view.RedirectURI, view.AvailableAtHost = uri, true
		view.PostLogoutURI, _ = s.ssoPostLogoutURI(ctx)
	}
	return view
}

func (s *Store) getSSO(w http.ResponseWriter, r *http.Request) {
	if !s.alertsAdmin(w, r) || !ownPage(w, r) {
		return
	}
	settings, err := s.control.SSO(r.Context())
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	reply(w, 200, s.ssoSettingsView(r.Context(), settings))
}

type ssoRequest struct {
	Enabled       bool     `json:"enabled"`
	Label         string   `json:"label"`
	Issuer        string   `json:"issuer"`
	ClientID      string   `json:"client_id"`
	ClientSecret  string   `json:"client_secret"`
	Scopes        []string `json:"scopes"`
	GroupsClaim   string   `json:"groups_claim"`
	AllowedUsers  []string `json:"allowed_users"`
	AllowedGroups []string `json:"allowed_groups"`
	PasswordLogin bool     `json:"password_login"`
}

func (s *Store) putSSO(w http.ResponseWriter, r *http.Request) {
	if !s.alertsAdmin(w, r) {
		return
	}
	var req ssoRequest
	// An empty or missing client_secret keeps the stored one.
	if !decode(w, r, &req, "enabled", "label", "issuer", "client_id", "scopes", "groups_claim", "allowed_users", "allowed_groups", "password_login") {
		return
	}
	before, err := s.control.SSO(r.Context())
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	saved, err := s.control.SetSSO(r.Context(), control.SSO(req), s.now())
	if errors.Is(err, control.ErrSSOFromEnvironment) {
		fail(w, r, 409, "sso_from_environment")
		return
	}
	if errors.Is(err, control.ErrInvalidSSO) {
		fail(w, r, 400, "invalid_sso")
		return
	}
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	// Whoever the new settings no longer let in loses their session now, not
	// when it would have ended.
	revoked, revokeErr := s.endSSOSessions(r, before, saved)
	s.audited(r, "security.sso", "security", "sso", ssoSessionsDetail(map[string]any{
		"enabled": saved.Enabled, "issuer": saved.Issuer, "client_id": saved.ClientID, "secret_changed": req.ClientSecret != "",
		"allowed_users": saved.AllowedUsers, "allowed_groups": saved.AllowedGroups, "password_login": saved.PasswordLogin,
	}, revoked))
	if revokeErr != nil {
		// The settings are saved; the console says so and the sessions can
		// still all be ended from Settings.
		slog.Error("single sign-on sessions not ended after saving the settings", "error", revokeErr)
		fail(w, r, 503, "persistence_failed")
		return
	}
	reply(w, 200, s.ssoSettingsView(r.Context(), saved))
}

// resetSSO forgets the settings saved from the admin console.
func (s *Store) resetSSO(w http.ResponseWriter, r *http.Request) {
	if !s.alertsAdmin(w, r) {
		return
	}
	before, err := s.control.SSO(r.Context())
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	if err := s.control.ResetSSO(r.Context()); errors.Is(err, control.ErrSSOFromEnvironment) {
		fail(w, r, 409, "sso_from_environment")
		return
	} else if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	settings, err := s.control.SSO(r.Context())
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	revoked, revokeErr := s.endSSOSessions(r, before, settings)
	s.audited(r, "security.sso_reset", "security", "sso", ssoSessionsDetail(nil, revoked))
	if revokeErr != nil {
		slog.Error("single sign-on sessions not ended after resetting the settings", "error", revokeErr)
		fail(w, r, 503, "persistence_failed")
		return
	}
	reply(w, 200, s.ssoSettingsView(r.Context(), settings))
}

// testSSO fetches the provider's discovery document for issuer, so a typo
// shows up before anyone is locked out by it.
func (s *Store) testSSO(w http.ResponseWriter, r *http.Request) {
	if !s.alertsAdmin(w, r) {
		return
	}
	var req struct {
		Issuer string `json:"issuer"`
	}
	if !decode(w, r, &req, "issuer") {
		return
	}
	issuer := strings.TrimSuffix(strings.TrimSpace(req.Issuer), "/")
	if !control.ValidIssuer(issuer) {
		fail(w, r, 400, "invalid_issuer")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	provider, err := oidc.NewProvider(s.oidcContext(ctx), issuer)
	if err != nil {
		fail(w, r, 502, "provider_unreachable")
		return
	}
	reply(w, 200, map[string]string{"authorization_endpoint": provider.Endpoint().AuthURL})
}
