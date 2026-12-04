package outlet

import (
	"cmp"
	"slices"
	"strings"

	"github.com/lawnect/meerkat/internal/control"
)

// The public limits reach the management host too: the rate limits (all of
// them while they are on, the per-client buckets, and rules for its name or
// for "*") and, of the connection limits, those that apply before routing
// (requests in flight per client, the idle timeout and the minimum upload
// speed). An MCP key may change the limits, but not so that they shut
// administrators out of the console or take its sign-in protection away:
// like the console IP limit, that stays with the console.

// rateLimitsReachConsole reports whether an MCP caller's change from before
// to after would tighten the limits on the management host, or loosen the
// rules written for it.
func rateLimitsReachConsole(before, after control.RateLimitSettings, adminHostname string) bool {
	if before.Enabled != after.Enabled {
		return true
	}
	for _, pair := range [][2]control.Limit{{before.PerIP, after.PerIP}, {before.PerSubnet, after.PerSubnet}, {before.PerAddress, after.PerAddress}} {
		if tighterLimit(pair[0], pair[1]) {
			return true
		}
	}
	return !slices.Equal(consoleRateRules(before.Endpoints, adminHostname), consoleRateRules(after.Endpoints, adminHostname))
}

// tighterLimit reports whether after limits harder than before: on where it
// was off, or with fewer requests per second or a smaller burst.
func tighterLimit(before, after control.Limit) bool {
	return after.On() && (!before.On() || after.RPS < before.RPS || after.Burst < before.Burst)
}

// consoleRateRules are the rules that apply on the management host, in a
// stable order.
func consoleRateRules(rules []control.EndpointLimit, adminHostname string) []control.EndpointLimit {
	var console []control.EndpointLimit
	for _, rule := range rules {
		host := strings.ToLower(strings.TrimSpace(rule.Host))
		if host == "*" || (adminHostname != "" && host == adminHostname) {
			rule.Host, rule.PathPrefix = host, strings.ToLower(rule.PathPrefix)
			console = append(console, rule)
		}
	}
	slices.SortFunc(console, func(a, b control.EndpointLimit) int {
		return cmp.Or(strings.Compare(a.Host, b.Host), strings.Compare(a.PathPrefix, b.PathPrefix))
	})
	return console
}

// connectionLimitsReachConsole reports whether an MCP caller's change would
// tighten a connection limit that applies on the management host. Zero
// means no limit.
func connectionLimitsReachConsole(before, after control.ConnectionLimits) bool {
	lower := func(before, after int) bool { return after != 0 && (before == 0 || after < before) }
	higher := func(before, after int) bool { return after != 0 && (before == 0 || after > before) }
	return lower(before.PerIPConcurrent, after.PerIPConcurrent) || lower(before.IdleTimeoutSeconds, after.IdleTimeoutSeconds) ||
		higher(before.MinUploadKBPerSecond, after.MinUploadKBPerSecond)
}
