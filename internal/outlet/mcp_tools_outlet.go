package outlet

// mcpOutletTools is the Outlet's own setup: its domains, how they are pointed
// at it in DNS, the tunnel address Connectors dial, and Outlet-wide traffic.
func mcpOutletTools() []mcpTool {
	domainName := "A lowercase DNS name with at least one dot, such as example.com: no IP address, wildcard, port or trailing dot."
	domainMode := func(what string) schema {
		return sEnum(what+" 'wildcard': one * DNS record points the management host and every public address at the Outlet. 'hosts': the management host and each public address get a record of their own, so the root and other names can stay on another server.", "wildcard", "hosts")
	}
	domainParam := pathParam("domain", "A registered domain such as example.com: the primary domain or one of the additional ones, as listed in 'domains' by get_outlet.")
	return []mcpTool{
		{
			Name:   "get_outlet",
			Title:  "Get the Outlet setup",
			Method: "GET",
			Path:   "/api/v1/outlet",
			Description: "Returns how this Outlet is set up. Call it first to learn which domains public addresses can be created under. " +
				"Fields: domain (the primary domain; empty until one is set), domains (the primary domain followed by the additional ones), " +
				"modes (per domain: 'wildcard' means one * DNS record points every name at the Outlet, 'hosts' means the management host and each public address need their own record), " +
				"admin_hostname (the management host that serves the console and the Connector API: a random label under the primary domain, such as k7m2x9qa.example.com), " +
				"domain_source ('environment' when the deployment fixes the primary domain, so it can't be replaced here; 'database' when it was set from the console), " +
				"tunnel {address, default_address, custom} (the host:port Connectors dial to open data tunnels; custom is true after set_tunnel_address) " +
				"and version (the Outlet's software version). Needs no arguments. Error: persistence_failed (503).",
		},
		{
			Name:   "set_primary_domain",
			Title:  "Set the primary domain",
			Method: "PUT",
			Path:   "/api/v1/outlet",
			Body: sObject("The new primary domain and, optionally, its DNS mode.", schema{
				"domain": sString(domainName),
				"mode":   domainMode("Optional DNS mode. Omit to keep the current one (a first domain starts as 'hosts')."),
			}, "domain"),
			Description: "Sets the primary domain, the one the management host lives under, or replaces it with another. " +
				"The management host admin_hostname is '<label>.<domain>' with a label made once and kept, so it moves with the domain: the console and Connectors then need DNS and a certificate for the new host before they can reach the Outlet there. " +
				"Replacing an existing domain is refused while any public address (route) exists; to change only the DNS mode, send the same domain with a mode (set_domain_mode does the same). " +
				"Caddy's configuration is rewritten, the management host's saved rate-limit rules follow it, and a default tunnel address follows the domain: Connectors get a new configuration revision and reconnect. " +
				"Returns the Outlet object, as get_outlet does. " +
				"Errors: invalid_domain (400), invalid_domain_mode (400), domain_from_environment (409: the deployment fixes the primary domain; only its mode can change), " +
				"admin_hostname_taken (409: a public address already uses the new management host), domain_has_routes (409: delete every route first), " +
				"domain_exists (409: overlaps an additional domain), proxy_reconcile_failed or persistence_failed (503).",
			Destructive: true,
			Idempotent:  true,
		},
		{
			Name:   "add_domain",
			Title:  "Add a domain",
			Method: "POST",
			Path:   "/api/v1/outlet/domains",
			Body: sObject("The additional domain and, optionally, its DNS mode.", schema{
				"domain": sString(domainName),
				"mode":   domainMode("Optional DNS mode; 'wildcard' when omitted."),
			}, "domain"),
			Description: "Registers an additional domain, so public addresses can also be created under it (create_route accepts a hostname below any registered domain). " +
				"A primary domain must exist first. A domain that overlaps a registered one (equal, a subdomain or a parent of it) is refused. " +
				"Meerkat creates no DNS records: point the domain (or, in 'hosts' mode, each address) at the Outlet's public IP yourself, then confirm with check_domain_dns. " +
				"Caddy gets a certificate for each public address on its first HTTPS request, so nothing else is needed. " +
				"Returns the updated Outlet object (HTTP 201), as get_outlet does. " +
				"Errors: invalid_domain (400: malformed, or no primary domain yet), invalid_domain_mode (400), domain_exists (409: overlaps a registered domain), " +
				"domain_from_environment (409: overlaps the domain the deployment sets), proxy_reconcile_failed or persistence_failed (503).",
		},
		{
			Name:   "remove_domain",
			Title:  "Remove an additional domain",
			Method: "DELETE",
			Path:   "/api/v1/outlet/domains/{domain}",
			Params: []mcpParam{domainParam},
			Description: "Unregisters an additional domain. The primary domain can't be removed, and neither can a domain that still has public addresses under it: delete those routes first (list_routes shows hostnames, delete_route removes them). " +
				"Because it must have no public addresses, no live address is lost; DNS records you created stay and are yours to delete. " +
				"Returns the updated Outlet object, as get_outlet does. " +
				"Errors: primary_domain (409), domain_has_routes (409), domain_not_found (404: not registered), proxy_reconcile_failed or persistence_failed (503).",
			Destructive: true,
			Idempotent:  true,
		},
		{
			Name:   "set_domain_mode",
			Title:  "Set a domain's DNS mode",
			Method: "PUT",
			Path:   "/api/v1/outlet/domains/{domain}/mode",
			Params: []mcpParam{domainParam},
			Body: sObject("The DNS mode.", schema{
				"mode": domainMode("The DNS mode this domain is expected to use."),
			}, "mode"),
			Description: "Switches a registered domain (primary or additional) between 'wildcard' and 'hosts' DNS records. " +
				"This only changes the DNS guidance and which names check_domain_dns looks up; routing and certificates stay the same and nothing goes offline. " +
				"Change the records at your DNS provider yourself, then run check_domain_dns. " +
				"Returns the updated Outlet object, as get_outlet does. " +
				"Errors: invalid_domain_mode (400), domain_not_found (404: the domain isn't registered), persistence_failed (503).",
			Idempotent: true,
		},
		{
			Name:   "check_domain_dns",
			Title:  "Check a domain's DNS",
			Method: "POST",
			Path:   "/api/v1/outlet/domains/{domain}/check-dns",
			Params: []mcpParam{domainParam},
			Description: "Looks up, from the Outlet, the names that must resolve to the Outlet for a registered domain, and returns what they resolve to. It changes nothing. " +
				"Which names depends on the domain's mode: the management host (primary domain only); in 'wildcard' mode a fresh random name like check-<12 characters>.<domain>, which proves the * record answers, plus public addresses a * record may not cover (two or more labels below the domain, or with another address below them); " +
				"in 'hosts' mode every public address under the domain; and the tunnel address's host when it belongs to the domain. The domain root is looked up only when it is the tunnel host. " +
				"Returns {checked_at, records: [{hostname, addresses: [IP], error?}]}, where error 'dns_lookup_failed' means the name didn't resolve. " +
				"It doesn't prove an address belongs to this Outlet: compare it with the Outlet's public IP. The whole check stops after 6 seconds. " +
				"Errors: domain_not_found (404), persistence_failed (503).",
			Idempotent: true,
		},
		{
			Name:   "set_tunnel_address",
			Title:  "Set the tunnel address",
			Method: "PUT",
			Path:   "/api/v1/outlet/tunnel",
			Body: sObject("The tunnel address.", schema{
				"address": sString("host or host:port that Connectors dial for data tunnels, for example tunnel.example.com:2333. A bare host gets the Outlet's tunnel port. Send an empty string to go back to the default. The host must be a public DNS name or a non-loopback IP address."),
			}, "address"),
			Description: "Sets the endpoint Connectors dial to open data tunnels, or restores the default with an empty address. " +
				"The default is '<admin_hostname>:<tunnel port>' (port 2333 unless configured), or the tunnel_remote_address of the Outlet's configuration; get_outlet shows address, default_address and custom. " +
				"Every tunnel that has a token gets the new address in a new configuration revision and reconnects at its next heartbeat, so a wrong address takes all of them down: test a candidate with check_tunnel_address first, and make sure the Connector servers' firewalls allow the connection. " +
				"Returns the Outlet object, as get_outlet does. " +
				"Errors: invalid_tunnel_address (400: malformed, port out of range, localhost or loopback), tunnel_default_unavailable (409: can't reset because there is no default, that is no primary domain and no configured address), persistence_failed (503).",
			Destructive: true,
			Idempotent:  true,
		},
		{
			Name:   "check_tunnel_address",
			Title:  "Check the tunnel address",
			Method: "POST",
			Path:   "/api/v1/outlet/tunnel/check",
			Body: sObject("The address to test; send {} to test the current one.", schema{
				"address": sString("Optional host or host:port to test, in the same form as set_tunnel_address. Omit to test the current tunnel address."),
			}),
			Description: "Tests a tunnel address from the Outlet: resolves its host (at most 8 addresses) and opens a TCP connection to each, then closes it without a handshake. Changes nothing. " +
				"Send {} to test the current address, or {\"address\": \"host:port\"} to test a candidate before set_tunnel_address. " +
				"Returns {checked_at, address, reachable (true when any connection succeeded), error? ('dns_lookup_failed'), results: [{address, reachable, latency_ms, error?}]}. " +
				"Per-address errors: connection_refused, timeout, unreachable, connection_failed, address_not_allowed (loopback, link-local, multicast and unspecified addresses are never dialled because a Connector couldn't reach them). " +
				"It shows only DNS and the published port as seen from the Outlet: it doesn't prove the listener is this Outlet, and it says nothing about the Connector's own network or firewall. " +
				"Errors: invalid_tunnel_address (400), tunnel_address_unset (409: nothing given and no address configured).",
			Idempotent: true,
		},
		{
			Name:   "get_outlet_usage",
			Title:  "Get Outlet-wide traffic",
			Method: "GET",
			Path:   "/api/v1/usage",
			Params: []mcpParam{
				{Name: "unit", In: "query", Required: true, Schema: sEnum("Bucket size. 'minute' totals are kept for 7 days; the others for 10 years.", "minute", "hour", "day", "month", "year")},
				{Name: "from", In: "query", Required: true, Schema: sString("Inclusive start, RFC 3339 such as 2026-10-26T00:00:00Z. It is aligned down to a bucket boundary in tz.")},
				{Name: "to", In: "query", Required: true, Schema: sString("Exclusive end, RFC 3339, after from.")},
				queryParam("tz", sString("IANA time zone that day, month and year buckets follow, such as Asia/Seoul. Defaults to UTC.")),
			},
			Description: "Returns request totals for the whole Outlet over a time range, split into calendar buckets, with each tunnel's share. " +
				"It counts public HTTP requests that Caddy served, read from its per-host metrics every 15 seconds; URLs, client IPs and headers are never stored. " +
				"Buckets cover [from, to) aligned to the unit in the zone tz, so day buckets follow local midnight (a daylight-saving day is 23 or 25 hours); at most 1000 buckets. Every bucket in the range appears, with zeros when nothing was recorded. " +
				"Returns {unit, updated_at (last collection), buckets: [{start, requests, request_bytes (estimated from request sizes), response_bytes (response body sizes), error_responses (HTTP 5xx), rate_limited (requests the Outlet refused with 429)}], " +
				"connectors: [{connector_id, name, requests, request_bytes, response_bytes, error_responses}] (busiest first; per-tunnel detail is kept for 30 days, so older ranges are partial)}. " +
				"Error: invalid_usage_range (400: from or to not RFC 3339, to not after from, unknown unit or time zone, or more than 1000 buckets); persistence_failed (503).",
		},
	}
}
