package outlet

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/lawnect/meerkat/internal/control"
)

// accessProviderView is the access provider as the admin API shows it:
// never the secret.
type accessProviderView struct {
	control.AccessProvider
	ClientSecret string `json:"client_secret,omitempty"`
	SecretSet    bool   `json:"client_secret_set"`
	SecretHint   string `json:"client_secret_hint"`
	RedirectURI  string `json:"redirect_uri"`
	Available    bool   `json:"available"`
}

func (s *Store) accessProviderView(ctx context.Context, provider control.AccessProvider) accessProviderView {
	view := accessProviderView{AccessProvider: provider, SecretSet: provider.ClientSecret != "", SecretHint: provider.SecretHint()}
	view.AccessProvider.ClientSecret = ""
	if uri, err := s.accessRedirectURI(ctx); err == nil {
		view.RedirectURI, view.Available = uri, true
	}
	return view
}

func (s *Store) getAccessProvider(w http.ResponseWriter, r *http.Request) {
	if !s.alertsAdmin(w, r) {
		return
	}
	provider, err := s.control.AccessProvider(r.Context())
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	reply(w, 200, s.accessProviderView(r.Context(), provider))
}

func (s *Store) putAccessProvider(w http.ResponseWriter, r *http.Request) {
	if !s.alertsAdmin(w, r) {
		return
	}
	var req control.AccessProvider
	// An empty or missing client_secret keeps the stored one.
	if !decode(w, r, &req, "enabled", "issuer", "client_id", "scopes", "groups_claim", "session_hours") {
		return
	}
	secretChanged := req.ClientSecret != ""
	s.saving.Lock()
	saved, revoked, err := s.saveAccessProvider(r.Context(), req)
	s.saving.Unlock()
	if errors.Is(err, control.ErrInvalidAccessProvider) {
		fail(w, r, 400, "invalid_access_provider")
		return
	}
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	s.audited(r, "security.access_provider", "security", "access_provider", map[string]any{
		"enabled": saved.Enabled, "issuer": saved.Issuer, "client_id": saved.ClientID, "secret_changed": secretChanged, "session_hours": saved.SessionHours, "sessions_revoked": revoked,
	})
	reply(w, 200, s.accessProviderView(r.Context(), saved))
}

// saveAccessProvider saves the provider, and ends every session when it
// isn't the provider they were signed in by any more: another issuer or
// client ID, or fewer hours than they were given. The key is replaced first
// and the provider saved after, so that a failure in between signs people out
// rather than leaves sessions of the old provider valid. The caller holds
// s.saving.
func (s *Store) saveAccessProvider(ctx context.Context, req control.AccessProvider) (saved control.AccessProvider, revoked bool, err error) {
	next, ok := req.Normalize()
	if !ok {
		return req, false, control.ErrInvalidAccessProvider
	}
	previous, err := s.control.AccessProvider(ctx)
	if err != nil {
		return req, false, err
	}
	if next.Issuer != previous.Issuer || next.ClientID != previous.ClientID || next.SessionHours < previous.SessionHours {
		key, err := s.control.RotateAccessKey(ctx, s.now())
		if err != nil {
			return req, false, err
		}
		s.access.key.Store(&key)
		revoked = true
	}
	saved, err = s.control.SetAccessProvider(ctx, req, s.now())
	if err == nil {
		s.access.enabled.Store(saved.Enabled)
	}
	return saved, revoked, err
}

// testAccessProvider fetches an issuer's discovery document, so a typo shows
// before anyone tries to sign in.
func (s *Store) testAccessProvider(w http.ResponseWriter, r *http.Request) {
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

// revokeAccessSessions replaces the session key: everyone signed in to a
// protected address signs in again.
func (s *Store) revokeAccessSessions(w http.ResponseWriter, r *http.Request) {
	if !s.alertsAdmin(w, r) {
		return
	}
	s.saving.Lock()
	key, err := s.control.RotateAccessKey(r.Context(), s.now())
	if err == nil {
		s.access.key.Store(&key)
	}
	s.saving.Unlock()
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	s.audited(r, "security.access_sessions_revoke", "security", "access_sessions", nil)
	w.WriteHeader(http.StatusNoContent)
}

type accessPoliciesView struct {
	Policies []control.AccessPolicy `json:"policies"`
	// Addresses are the public addresses a policy can protect.
	Addresses []string `json:"addresses"`
	// Damaged says the saved policies failed the checks, so what they name
	// is closed (see closedAccess) until they are saved again.
	Damaged bool `json:"damaged,omitempty"`
	// Revision names this list. A PUT that sends it is refused if the list
	// changed since, so a console left open can't undo another's changes.
	Revision string `json:"revision"`
}

func (s *Store) accessPoliciesView(ctx context.Context, policies control.AccessPolicies) (accessPoliciesView, error) {
	routing, err := s.control.Routing(ctx)
	if err != nil {
		return accessPoliciesView{}, err
	}
	return accessPoliciesView{Policies: policies.Policies, Addresses: routing.Hostnames(), Revision: policiesRevision(policies.Policies)}, nil
}

// policiesRevision is a digest of the list as GET shows it, so it changes
// exactly when what an administrator saw would.
func policiesRevision(policies []control.AccessPolicy) string {
	raw, _ := json.Marshal(policies)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

// currentPolicies are the saved policies as GET shows them.
func (s *Store) currentPolicies(ctx context.Context) (control.AccessPolicies, error) {
	policies, err := s.control.AccessPolicies(ctx)
	if errors.Is(err, control.ErrStoredAccessPolicies) {
		return policies.Readable(), nil
	}
	return policies, err
}

func (s *Store) getAccessPolicies(w http.ResponseWriter, r *http.Request) {
	if !s.alertsAdmin(w, r) {
		return
	}
	// Saved policies that no longer pass the checks show as read, to be
	// fixed and saved again.
	policies, err := s.control.AccessPolicies(r.Context())
	damaged := errors.Is(err, control.ErrStoredAccessPolicies)
	if err != nil && !damaged {
		fail(w, r, 503, "persistence_failed")
		return
	}
	if damaged {
		policies = policies.Readable()
	}
	// The same list currentPolicies gives, so the revision matches.
	view, err := s.accessPoliciesView(r.Context(), policies)
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	view.Damaged = damaged
	reply(w, 200, view)
}

// policyBody is a policy as PUT sends it. A console from before conditions
// (0.7 and earlier), left open across the upgrade, sends the fields they
// replaced: outdated says so, and the policies are refused rather than
// saved without what those fields said. Unknown fields are refused, as for
// the rest of the body.
type policyBody struct {
	control.AccessPolicy
	outdated bool
}

var outdatedPolicyKeys = []string{"all_paths", "methods", "require_token", "tokens", "ip_tags", "ip_ranges"}

func (p *policyBody) UnmarshalJSON(raw []byte) error {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		return err
	}
	if slices.ContainsFunc(outdatedPolicyKeys, func(key string) bool { _, ok := keys[key]; return ok }) {
		p.outdated = true
		return nil
	}
	var body struct {
		control.AccessPolicy
		Conditions []conditionBody `json:"conditions"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&body); err != nil {
		return err
	}
	if body.Conditions == nil {
		return errMissingConditions
	}
	p.AccessPolicy = body.AccessPolicy
	p.Conditions = make([]control.AccessCondition, len(body.Conditions))
	for i, c := range body.Conditions {
		p.Conditions[i] = control.AccessCondition(c)
	}
	return nil
}

var errMissingConditions = errors.New("policy without conditions")

// conditionBody is a condition as PUT sends it, with every key: a missing
// "not" would turn the condition around, missing values would leave it
// matching nothing.
type conditionBody control.AccessCondition

func (c *conditionBody) UnmarshalJSON(raw []byte) error {
	type plain control.AccessCondition
	return decodeEntry(raw, (*plain)(c), "field", "operator", "not", "values")
}

func (s *Store) putAccessPolicies(w http.ResponseWriter, r *http.Request) {
	if !s.alertsAdmin(w, r) {
		return
	}
	var body struct {
		Policies []policyBody `json:"policies"`
		// Revision, when sent, is the list the change was made to.
		Revision string `json:"revision"`
	}
	if !decodeLimited(w, r, &body, maxBlockRulesBody, "policies") {
		return
	}
	req := control.AccessPolicies{Policies: make([]control.AccessPolicy, 0, len(body.Policies))}
	for _, policy := range body.Policies {
		if policy.outdated {
			fail(w, r, 400, "access_policies_outdated")
			return
		}
		req.Policies = append(req.Policies, policy.AccessPolicy)
	}
	s.saving.Lock()
	if body.Revision != "" {
		current, err := s.currentPolicies(r.Context())
		if err != nil {
			s.saving.Unlock()
			fail(w, r, 503, "persistence_failed")
			return
		}
		if policiesRevision(current.Policies) != body.Revision {
			s.saving.Unlock()
			fail(w, r, 409, "access_policies_changed")
			return
		}
	}
	saved, err := s.control.SetAccessPolicies(r.Context(), req, s.now())
	if err == nil {
		var book control.IPAddresses
		var damaged bool
		if book, damaged, err = s.ipAddressBook(r.Context()); err == nil {
			s.access.config.Store(compileAccess(saved, book, damaged))
		}
	}
	s.saving.Unlock()
	if errors.Is(err, control.ErrInvalidAccessPolicies) {
		fail(w, r, 400, "invalid_access_policies")
		return
	}
	if errors.Is(err, control.ErrStoredIPAddresses) {
		fail(w, r, 409, "ip_addresses_damaged")
		return
	}
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	// What each policy does, under which conditions and for whom, in
	// order; path values can be long and say only where.
	type loggedCondition struct {
		Field    string   `json:"field"`
		Operator string   `json:"operator"`
		Not      bool     `json:"not,omitempty"`
		Values   []string `json:"values,omitempty"`
	}
	type logged struct {
		Name       string            `json:"name"`
		Enabled    bool              `json:"enabled"`
		Action     string            `json:"action"`
		Hosts      []string          `json:"hosts"`
		Conditions []loggedCondition `json:"conditions,omitempty"`
		Everyone   bool              `json:"allow_everyone,omitempty"`
		Users      []string          `json:"allowed_users,omitempty"`
		Groups     []string          `json:"allowed_groups,omitempty"`
		Admins     bool              `json:"allow_admins,omitempty"`
	}
	policies := make([]logged, 0, len(saved.Policies))
	for _, p := range saved.Policies {
		var conditions []loggedCondition
		for _, c := range p.Conditions {
			entry := loggedCondition{Field: c.Field, Operator: c.Operator, Not: c.Not}
			if c.Field != control.ConditionPath {
				entry.Values = c.Values
			}
			conditions = append(conditions, entry)
		}
		policies = append(policies, logged{p.Name, p.Enabled, p.Action, p.Hosts, conditions, p.AllowEveryone, p.AllowedUsers, p.AllowedGroups, p.AllowAdmins})
	}
	s.audited(r, "security.access_policies", "security", "access_policies", map[string]any{"policies": policies})
	view, err := s.accessPoliciesView(r.Context(), saved)
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	reply(w, 200, view)
}

// accessTokenView is an access token as the admin API shows it: never its
// secret, and with where it is used: the policies that allow it and when it
// last let a request in ("" never).
type accessTokenView struct {
	ID string `json:"id"`
	control.AccessTokenScope
	CreatedAt  string            `json:"created_at"`
	ExpiresAt  string            `json:"expires_at"`
	LastUsedAt string            `json:"last_used_at"`
	Policies   []accessPolicyRef `json:"policies"`
}

type accessPolicyRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type accessTokensView struct {
	Tokens []accessTokenView `json:"tokens"`
	// Addresses are the public addresses a token can be limited to.
	Addresses []string `json:"addresses"`
}

// accessTokenViews shows tokens with the policies that require them, by
// name or as any token on an address they share, and their last use, saved
// or since the last save.
func (s *Store) accessTokenViews(ctx context.Context, tokens []control.AccessToken) ([]accessTokenView, error) {
	policies, err := s.control.AccessPolicies(ctx)
	if err != nil && !errors.Is(err, control.ErrStoredAccessPolicies) {
		return nil, err
	}
	used, err := s.control.AccessTokenUse(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]accessTokenView, 0, len(tokens))
	for _, token := range tokens {
		view := accessTokenView{ID: token.ID, AccessTokenScope: token.AccessTokenScope, CreatedAt: token.CreatedAt, ExpiresAt: token.ExpiresAt, Policies: []accessPolicyRef{}}
		last := used[token.ID]
		if recent, ok := s.access.used.Load(token.ID); ok && recent.(time.Time).After(last) {
			last = recent.(time.Time)
		}
		if !last.IsZero() {
			view.LastUsedAt = last.UTC().Format(time.RFC3339)
		}
		for _, policy := range policies.Policies {
			anyToken := slices.ContainsFunc(policy.Conditions, func(c control.AccessCondition) bool {
				return c.Field == control.ConditionToken && !c.Not && c.Operator == control.AccessAnyToken
			})
			// A policy that takes the token, not one that turns it away.
			names := slices.ContainsFunc(policy.Conditions, func(c control.AccessCondition) bool {
				return c.Field == control.ConditionToken && !c.Not && slices.Contains(c.Values, token.ID)
			})
			if names || anyToken && slices.ContainsFunc(policy.Hosts, func(host string) bool {
				return slices.ContainsFunc(token.Hosts, func(other string) bool { return hostsMeet(host, other) })
			}) {
				view.Policies = append(view.Policies, accessPolicyRef{policy.ID, policy.Name})
			}
		}
		views = append(views, view)
	}
	return views, nil
}

// getAccessMetrics returns what access policies decided over a range, in
// calendar buckets of a unit, as the dashboard reads traffic, and by policy.
func (s *Store) getAccessMetrics(w http.ResponseWriter, r *http.Request) {
	if !s.alertsAdmin(w, r) {
		return
	}
	unit, from, to, location, ok := usageRange(w, r)
	if !ok {
		return
	}
	// What was counted since the last save is saved first, so the console
	// sees requests just made.
	s.flushAccessCounts(r.Context())
	series, err := s.control.AccessSeries(r.Context(), unit, from, to, location)
	if errors.Is(err, control.ErrInvalidUsageRange) {
		fail(w, r, 400, "invalid_usage_range")
		return
	}
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	reply(w, 200, series)
}

// hostsMeet reports whether two addresses, names or "*.domain", cover some
// address in common.
func hostsMeet(a, b string) bool {
	under := func(wild, host string) bool {
		return strings.HasPrefix(wild, "*.") && strings.HasSuffix(host, wild[1:])
	}
	return a == b || under(a, b) || under(b, a)
}

func (s *Store) getAccessTokens(w http.ResponseWriter, r *http.Request) {
	if !s.alertsAdmin(w, r) {
		return
	}
	tokens, err := s.control.AccessTokens(r.Context())
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	views, err := s.accessTokenViews(r.Context(), tokens)
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	routing, err := s.control.Routing(r.Context())
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	reply(w, 200, accessTokensView{Tokens: views, Addresses: routing.Hostnames()})
}

// createAccessToken makes an access token and answers with its value, the
// only time it is shown.
func (s *Store) createAccessToken(w http.ResponseWriter, r *http.Request) {
	if !s.alertsAdmin(w, r) {
		return
	}
	var req struct {
		control.AccessTokenScope
		// ExpiresDays is how many days the token works; 0 is for good.
		ExpiresDays int `json:"expires_days"`
	}
	if !decode(w, r, &req, "name", "hosts", "ranges", "expires_days") {
		return
	}
	if req.ExpiresDays < 0 || req.ExpiresDays > 3650 {
		fail(w, r, 400, "invalid_access_token")
		return
	}
	var expires time.Time
	if req.ExpiresDays > 0 {
		expires = s.now().AddDate(0, 0, req.ExpiresDays)
	}
	s.saving.Lock()
	token, value, err := s.control.CreateAccessToken(r.Context(), req.AccessTokenScope, expires, s.now())
	if err == nil {
		err = s.reloadAccessTokens(context.WithoutCancel(r.Context()))
	}
	s.saving.Unlock()
	if errors.Is(err, control.ErrInvalidAccessToken) {
		fail(w, r, 400, "invalid_access_token")
		return
	}
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	s.audited(r, "security.access_token_create", "access_token", token.ID, map[string]any{"name": token.Name, "hosts": token.Hosts, "ranges": token.Ranges, "expires_at": token.ExpiresAt})
	views, err := s.accessTokenViews(r.Context(), []control.AccessToken{token})
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	reply(w, 201, map[string]any{"token": views[0], "value": value})
}

// updateAccessToken changes a token's name and where it can be used; its
// value stays.
func (s *Store) updateAccessToken(w http.ResponseWriter, r *http.Request) {
	if !s.alertsAdmin(w, r) {
		return
	}
	var req control.AccessTokenScope
	if !decode(w, r, &req, "name", "hosts", "ranges") {
		return
	}
	s.saving.Lock()
	token, err := s.control.UpdateAccessToken(r.Context(), r.PathValue("id"), req, s.now())
	if err == nil {
		// Saved: the tokens are read back even if the request has gone, and
		// should that fail, the token stops rather than keep its old scope.
		if err = s.reloadAccessTokens(context.WithoutCancel(r.Context())); err != nil {
			s.forgetAccessToken(token.ID)
			s.audited(r, "security.access_token_update", "access_token", token.ID, map[string]any{"name": token.Name, "hosts": token.Hosts, "ranges": token.Ranges})
		}
	}
	s.saving.Unlock()
	switch {
	case errors.Is(err, control.ErrInvalidAccessToken):
		fail(w, r, 400, "invalid_access_token")
		return
	case errors.Is(err, control.ErrAccessTokenNotFound):
		fail(w, r, 404, "access_token_not_found")
		return
	case err != nil:
		fail(w, r, 503, "persistence_failed")
		return
	}
	s.audited(r, "security.access_token_update", "access_token", token.ID, map[string]any{"name": token.Name, "hosts": token.Hosts, "ranges": token.Ranges})
	views, err := s.accessTokenViews(r.Context(), []control.AccessToken{token})
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	reply(w, 200, views[0])
}

// deleteAccessToken deletes an access token no policy names.
func (s *Store) deleteAccessToken(w http.ResponseWriter, r *http.Request) {
	if !s.alertsAdmin(w, r) {
		return
	}
	s.saving.Lock()
	token, err := s.control.DeleteAccessToken(r.Context(), r.PathValue("id"), s.now())
	if err == nil {
		// Deleted: should the tokens not read back, it still stops at once.
		if s.reloadAccessTokens(context.WithoutCancel(r.Context())) != nil {
			s.forgetAccessToken(token.ID)
		}
		s.access.used.Delete(token.ID)
	}
	s.saving.Unlock()
	switch {
	case errors.Is(err, control.ErrAccessTokenNotFound):
		fail(w, r, 404, "access_token_not_found")
	case errors.Is(err, control.ErrAccessTokenInUse):
		fail(w, r, 409, "access_token_in_use")
	case err != nil:
		fail(w, r, 503, "persistence_failed")
	default:
		s.audited(r, "security.access_token_delete", "access_token", token.ID, map[string]any{"name": token.Name})
		w.WriteHeader(http.StatusNoContent)
	}
}
