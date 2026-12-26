package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"dockyard/internal/store"

	"github.com/coreos/go-oidc/v3/oidc"
)

// A robot can sign in without a stored secret: a CI job or an agent presents
// the short-lived token its own platform signed for it (GitHub Actions,
// Keycloak…) as the password. The robot names the issuer it trusts, the
// audience the token must be made for, and the claims it must carry.

const (
	maxIdentityClaims  = 10
	maxClaimValues     = 20
	issuerTimeout      = 10 * time.Second
	issuerRetryAfter   = 10 * time.Second
	maxWorkloadTokenKB = 16
)

// CheckIdentity validates and normalises a robot's trust rule. A rule that
// says nothing about who holds the token would let in every user of the
// issuer: all of GitHub, for instance.
func CheckIdentity(id *store.RobotIdentity) error {
	id.Issuer, id.Audience = strings.TrimSpace(id.Issuer), strings.TrimSpace(id.Audience)
	if err := providerURL("issuer", id.Issuer); err != nil {
		return err
	}
	if u, err := url.Parse(id.Issuer); err != nil || (u.Scheme != "https" && u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1") {
		return errors.New("issuer must use https: its signing keys are fetched from there")
	}
	if id.Audience == "" || len(id.Audience) > 255 {
		return errors.New("audience is required: it keeps a token made for another service from being accepted here")
	}
	if len(id.Claims) == 0 || len(id.Claims) > maxIdentityClaims {
		return fmt.Errorf("give between 1 and %d claims: without any, every account of the issuer could sign in", maxIdentityClaims)
	}
	claims := make(map[string]store.ClaimValues, len(id.Claims))
	for name, patterns := range id.Claims {
		name = strings.TrimSpace(name)
		if !validClaimName(name) {
			return fmt.Errorf("%q is not a claim name", name)
		}
		if name == "iss" || name == "aud" {
			return fmt.Errorf("%s has its own field", name)
		}
		if len(patterns) == 0 || len(patterns) > maxClaimValues {
			return fmt.Errorf("claim %s takes between 1 and %d values", name, maxClaimValues)
		}
		values := make(store.ClaimValues, 0, len(patterns))
		for _, pattern := range patterns {
			pattern = strings.TrimSpace(pattern)
			if pattern == "" || len(pattern) > 255 {
				return fmt.Errorf("claim %s needs values of at most 255 characters", name)
			}
			if strings.HasPrefix(pattern, "*") {
				return fmt.Errorf("claim %s: a value starting with * would accept anyone", name)
			}
			if !slices.Contains(values, pattern) {
				values = append(values, pattern)
			}
		}
		claims[name] = values
	}
	id.Claims = claims
	return nil
}

// issuers remembers the signing keys of each trusted issuer.
type issuers struct {
	mu    sync.Mutex
	known map[string]*issuerState
}

type issuerState struct {
	mu       sync.Mutex
	provider *oidc.Provider
	failedAt time.Time
	err      error
}

func (i *issuers) provider(ctx context.Context, issuer string) (*oidc.Provider, error) {
	i.mu.Lock()
	if i.known == nil {
		i.known = map[string]*issuerState{}
	}
	state := i.known[issuer]
	if state == nil {
		state = &issuerState{}
		i.known[issuer] = state
	}
	i.mu.Unlock()

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.provider != nil {
		return state.provider, nil
	}
	if state.err != nil && time.Since(state.failedAt) < issuerRetryAfter {
		return nil, state.err
	}
	// The provider keeps this context to refresh its keys later: it must not
	// be the request's.
	type result struct {
		provider *oidc.Provider
		err      error
	}
	done := make(chan result, 1)
	go func() {
		p, err := oidc.NewProvider(context.Background(), issuer)
		done <- result{p, err}
	}()
	var r result
	select {
	case r = <-done:
	case <-ctx.Done():
		r.err = ctx.Err()
	}
	state.provider, state.err, state.failedAt = r.provider, r.err, time.Now()
	return r.provider, r.err
}

// verifyWorkload checks a token against a robot's rule.
func (m *Manager) verifyWorkload(id *store.RobotIdentity, token string) error {
	if len(token) > maxWorkloadTokenKB<<10 {
		return errors.New("token too long")
	}
	ctx, cancel := context.WithTimeout(context.Background(), issuerTimeout)
	defer cancel()
	provider, err := m.issuers.provider(ctx, id.Issuer)
	if err != nil {
		return fmt.Errorf("issuer unreachable: %w", err)
	}
	// Signature, issuer, audience and expiry.
	verified, err := provider.VerifierContext(ctx, &oidc.Config{ClientID: id.Audience}).Verify(ctx, token)
	if err != nil {
		return err
	}
	var claims map[string]json.RawMessage
	if err := verified.Claims(&claims); err != nil {
		return err
	}
	for name, patterns := range id.Claims {
		if !slices.ContainsFunc(patterns, func(pattern string) bool { return claimMatches(claims[name], pattern) }) {
			return fmt.Errorf("claim %s does not match the robot's rule", name)
		}
	}
	return nil
}

// claimMatches compares a claim with a pattern where * stands for anything.
// Case matters. In a list (Keycloak groups), one matching entry is enough.
func claimMatches(raw json.RawMessage, pattern string) bool {
	if len(raw) == 0 {
		return false
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		for _, item := range list {
			if claimMatches(item, pattern) {
				return true
			}
		}
		return false
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		text = string(raw) // number or boolean, as written
		if strings.HasPrefix(text, "{") || text == "null" {
			return false
		}
	}
	return wildcardMatch(pattern, text)
}

// authenticateWorkload logs why a token was refused: the client only sees
// "invalid credentials", and a wrong claim is otherwise impossible to find.
func (m *Manager) authenticateWorkload(r *store.Robot, token string) bool {
	if err := m.verifyWorkload(r.Identity, token); err != nil {
		slog.Warn("robot: token refused", "robot", r.Name, "issuer", r.Identity.Issuer, "err", err)
		return false
	}
	return true
}
