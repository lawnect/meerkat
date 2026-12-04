package outlet

// rateBucket is the schema of one token bucket of the rate limits.
func rateBucket(what string) schema {
	return sObject(what+" Both 0 turns this limit off; otherwise rps is 1 to 10000 and burst is at least rps, up to 100000.", schema{
		"rps":   sInteger("Sustained requests per second; 0 together with burst 0 turns the limit off.", 0, 10000),
		"burst": sInteger("How many requests may arrive at once before the rate applies (the bucket size), at least rps.", 0, 100000),
	}, "rps", "burst")
}

// rangeList is a list of IP addresses and CIDR ranges.
func rangeList(what string, max int) schema {
	return sArray(what, sString("An IPv4 or IPv6 address or a CIDR range such as 203.0.113.0/24."), max)
}

// maxLength adds an upper bound to a string schema.
func maxLength(s schema, n int) schema {
	s["maxLength"] = n
	return s
}

// hostEntry is one per-hostname entry of the connection limits.
func hostEntry(description, valueName string, value schema) schema {
	return sObject(description, schema{
		"host":    sString("A lowercase public hostname such as app.example.com (no wildcard). Each hostname once per list."),
		valueName: value,
	}, "host", valueName)
}

func mcpSecurityTools() []mcpTool {
	rateLimitBody := sObject("The whole rate limit setting.", schema{
		"enabled":     sBoolean("false turns every rate limit off."),
		"per_ip":      rateBucket("Requests from one client address (an IPv6 client counts by its /64)."),
		"per_subnet":  rateBucket("Requests from one subnet (IPv4 /24, IPv6 /56)."),
		"per_address": rateBucket("Requests to one public hostname, from all clients together."),
		"endpoints": sArray("Rules for particular hostnames and path prefixes, up to 50, each host and path_prefix pair once (compared without regard to case). For a request, the rule with the longest matching path prefix applies; a named host wins over * at equal length.", sObject("One endpoint rule.", schema{
			"host":        sString("A lowercase hostname, or * for every host."),
			"path_prefix": sString("Begins with /, up to 256 characters without whitespace; lowercased on saving. It keeps prefix semantics: /login also matches /login-anything."),
			"rps":         sInteger("Sustained requests per second, 1 to 10000.", 1, 10000),
			"burst":       sInteger("Bucket size, at least rps, up to 100000.", 1, 100000),
			"per":         sEnum("total: one bucket for all clients together. ip: one bucket per client address.", "total", "ip"),
		}, "host", "path_prefix", "rps", "burst", "per"), 50),
	}, "enabled", "per_ip", "per_subnet", "per_address", "endpoints")

	connectionLimitsBody := sObject("The whole connection limit setting.", schema{
		"max_upload_mb":            sInteger("Largest request body in MiB, 0 to 102400; 0 means no limit. A declared length over it gets 413.", 0, 102400),
		"per_ip_concurrent":        sInteger("Requests in progress at once for one client address (IPv6 by /56), 0 to 1000000; 0 means no limit. Over it: 429.", 0, 1000000),
		"total_concurrent":         sInteger("Requests being passed to services at once, in total, 0 to 1000000; 0 means no limit. Over it: 503. The admin host and Connector API don't count.", 0, 1000000),
		"idle_timeout_seconds":     sInteger("An upload or download making no progress this long is cut. 0 (off) or 5 to 3600.", 0, 3600),
		"min_upload_kb_per_second": sInteger("An upload averaging below this speed is cut (after the first idle period), 0 to 100000; 0 means no limit.", 0, 100000),
		"hosts":                    sArray("Per-hostname body size limits that replace max_upload_mb, up to 50.", hostEntry("A hostname's own upload limit.", "max_upload_mb", sInteger("Largest request body in MiB for this host, 0 to 102400; 0 lifts the limit for this host.", 0, 102400)), 50),
		"response_timeout_seconds": sInteger("How long a service may take to send its response headers (a stream may then go on), 0 (no limit) or 5 to 3600. Over it: 504.", 0, 3600),
		"response_timeouts":        sArray("Per-hostname response timeouts that replace response_timeout_seconds, up to 50.", hostEntry("A hostname's own response timeout.", "response_timeout_seconds", sInteger("Seconds for this host: 0 (no limit) or 5 to 3600.", 0, 3600)), 50),
		"request_timeout_minutes":  sInteger("How long a proxied request may take from arrival to the end of its response, 0 (no limit) or 1 to 1440 minutes. A request still going is ended: 504 before the service answered, 408 during an upload, cut while streaming. WebSocket connections don't count.", 0, 1440),
		"request_timeouts":         sArray("Per-hostname request durations that replace request_timeout_minutes, up to 50.", hostEntry("A hostname's own request duration limit.", "request_timeout_minutes", sInteger("Minutes for this host: 0 (no limit) or 1 to 1440.", 0, 1440)), 50),
	}, "max_upload_mb", "per_ip_concurrent", "total_concurrent", "idle_timeout_seconds", "min_upload_kb_per_second", "hosts",
		"response_timeout_seconds", "response_timeouts", "request_timeout_minutes", "request_timeouts")

	blockRulesBody := sObject("The whole rule list; nothing else (leave out hits, defaults and addresses).", schema{
		"rules": sArray("Every rule to keep, in the order you want, up to 50. A rule left out is deleted. Start from what get_block_rules returned.", sObject("One rule.", schema{
			"id":      sString("The rule's ID as get_block_rules returned it; omit it for a new rule (an ID is made). Up to 32 characters: letters, digits, - and _. The ID honeypot is the built-in ban rule."),
			"name":    sString("A name, 1 to 64 characters without control characters."),
			"enabled": sBoolean("true applies the rule. Omitting it means false (saved but inactive), so always send it."),
			"ban":     sBoolean("true also bans the client that matched: for the ban time (list_client_bans, update_client_ban_settings) every request from it to any public address is refused. Omitting it means false."),
			"hosts": sArray("Public addresses the rule applies to: lowercase hostnames or *.example.com wildcards (names under example.com at any depth, not example.com itself), up to 200 different ones. An empty list, or omitting it, means every public address.",
				sString("A hostname or *.hostname."), 0),
			"conditions": minItems(sArray("Conditions on the request path; the rule matches when any one holds. 1 to 50.", sObject("One condition.", schema{
				"operator": sEnum("How the path is compared: equals, starts_with, ends_with, contains, or matches (an RE2 regular expression, case-insensitive).", "equals", "starts_with", "ends_with", "contains", "matches"),
				"value":    sString("What to compare with, 1 to 512 bytes without control characters. For equals and starts_with it begins with /. The path is decoded, cleaned and lowercased first, so write values lowercase; a condition also matches the path with a trailing slash."),
			}, "operator", "value"), 50), 1),
		}, "name", "conditions"), 50),
	}, "rules")

	return []mcpTool{
		{
			Name:   "get_rate_limits",
			Title:  "Get rate limits",
			Method: "GET",
			Path:   "/api/v1/security/rate-limit",
			Description: `Returns the request rate limits of the public listener: {"enabled", "per_ip", "per_subnet", "per_address", "endpoints"}. Each of per_ip (one client address; IPv6 by /64), per_subnet (IPv4 /24, IPv6 /56) and per_address (one public hostname, all clients together) is {"rps", "burst"}, a token bucket where 0 and 0 mean off. endpoints is a list of rules {"host", "path_prefix", "rps", "burst", "per"} for a hostname (or * for all) and path prefix, counted over all clients ("total") or per client ("ip").

A request over any limit is answered 429 with Retry-After: 1. Only public requests are limited; the local admin port is not. The defaults are 300 per second (burst 1000) per IP, 1500 (burst 5000) per subnet, no per-hostname limit, and a rule for the admin host's /api/v1/session (the sign-in path) of 3 per second (burst 30) per IP. Change them with update_rate_limits.`,
		},
		{
			Name:   "update_rate_limits",
			Title:  "Update rate limits",
			Method: "PUT",
			Path:   "/api/v1/security/rate-limit",
			Body:   rateLimitBody,
			Description: `Replaces the rate limits (see get_rate_limits) and applies them at once, without a restart. Send the whole object get_rate_limits returned with only your change: every field is required (both rps and burst of each bucket), and an endpoint rule you leave out is deleted. Too low a limit turns real visitors away with 429.

Over MCP these limits can't be changed in ways that reach the admin console on the management host (admin_hostname in get_outlet), which they also apply to: enabled must stay as it is, per_ip, per_subnet and per_address can be raised or turned off but not lowered or turned on, and endpoint rules for the management host or for "*" (such as the default rule that protects its sign-in path) must be sent back unchanged. Such a change is refused with 403 mcp_console_limits; it is made in the console.

Requests over any limit are rejected with 429 and a note saying which limit triggered. This protects at the application layer only; it can't stop a flood that saturates the network link. Answers the saved settings. Errors: 400 invalid_rate_limit (a value out of range, burst below rps, a bad host or path_prefix, a duplicate host and path_prefix, more than 50 endpoints), 400 invalid_request (a field is missing, null or has the wrong type), 403 mcp_console_limits, 503 persistence_failed.`,
			Destructive: true,
			Idempotent:  true,
		},
		{
			Name:   "get_connection_limits",
			Title:  "Get connection limits",
			Method: "GET",
			Path:   "/api/v1/security/connection-limits",
			Description: `Returns the limits that stop one request or one client from holding the Outlet's resources: {"max_upload_mb", "per_ip_concurrent", "total_concurrent", "idle_timeout_seconds", "min_upload_kb_per_second", "hosts", "response_timeout_seconds", "response_timeouts", "request_timeout_minutes", "request_timeouts"}. 0 turns a limit off. hosts, response_timeouts and request_timeouts hold per-hostname overrides of max_upload_mb, response_timeout_seconds and request_timeout_minutes ({"host", ...}).

Defaults: 100 MiB request body, 512 requests at once per client address, 4096 at once in total, 30 seconds without progress, 1 KB/s minimum upload speed, 60 seconds for a service to start answering, 60 minutes per request. Change them with update_connection_limits. Raise the response timeout of a hostname whose service is slow to start answering (for example an LLM gateway), and the request duration of a hostname with long downloads, uploads or event streams.`,
		},
		{
			Name:   "update_connection_limits",
			Title:  "Update connection limits",
			Method: "PUT",
			Path:   "/api/v1/security/connection-limits",
			Body:   connectionLimitsBody,
			Description: `Replaces the connection limits (see get_connection_limits) and applies them at once. Send the whole object get_connection_limits returned with only your change: all ten fields are required, each per-hostname entry needs both its keys, and an override you leave out is deleted. 0 turns a limit off, and a per-host 0 lifts that host's limit.

Effects when exceeded: a body over max_upload_mb gets 413, over per_ip_concurrent 429, over total_concurrent 503, a service slower than the response timeout 504, a request longer than the request duration is ended (504, 408 during an upload, or cut while streaming; WebSocket connections don't count). Limits that are too low cut real traffic; limits of 0 leave the Outlet open to resource exhaustion.

per_ip_concurrent, idle_timeout_seconds and min_upload_kb_per_second also apply to the admin console on the management host, so over MCP they can be raised or turned off (0) but not tightened: a lower per_ip_concurrent or idle_timeout_seconds, a higher min_upload_kb_per_second, or turning one on is refused with 403 mcp_console_limits and made in the console.

Answers the saved limits. Errors: 400 invalid_connection_limits (a value out of range, a bad or repeated hostname, more than 50 entries in a list), 400 invalid_request (a field or an entry key is missing or null, or has the wrong type), 403 mcp_console_limits, 503 persistence_failed.`,
			Destructive: true,
			Idempotent:  true,
		},
		{
			Name:        "get_hsts",
			Title:       "Get HSTS",
			Method:      "GET",
			Path:        "/api/v1/security/hsts",
			Description: `Returns whether public addresses send the Strict-Transport-Security header: {"enabled": bool}. When enabled (the default), HTTPS responses of public addresses, the app's and the Outlet's own, carry Strict-Transport-Security: max-age=31536000 (a year, subdomains not included), so a browser that has visited an address opens it only over HTTPS. An app that sends its own header keeps it. The admin console always sends it. Change it with update_hsts.`,
		},
		{
			Name:        "update_hsts",
			Title:       "Update HSTS",
			Method:      "PUT",
			Path:        "/api/v1/security/hsts",
			Body:        sObject("", schema{"enabled": sBoolean("true sends Strict-Transport-Security on public addresses, false stops sending it.")}, "enabled"),
			Description: `Turns the Strict-Transport-Security header of public addresses on or off, at once. Browsers that already received the header keep using HTTPS for their address until its year runs out, so turn it off only before moving a public address to a server without HTTPS, and expect turning it on to stick in browsers for a year. Answers {"enabled": bool}. Errors: 400 invalid_request (enabled missing or not a boolean), 503 persistence_failed.`,
			Idempotent:  true,
		},
		{
			Name:   "get_tunnel_guard",
			Title:  "Get tunnel port protection",
			Method: "GET",
			Path:   "/api/v1/security/tunnel-guard",
			Description: `Returns the tunnel port protection: how the Outlet treats connections to the public tunnel port (where Connectors connect) from clients it doesn't know. Answer: {"settings": {"mode", "allowed"}, "stats": {"active", "accepted", "refused": {"rate", "busy", "idle", "strict"}}, "connectors": [{"client", "last_seen"}], "warnings": [{"code", "client", "last_seen"}]}.

mode limited (default): unknown clients are held to rate and concurrency limits (120 new connections a minute and 32 at once each, 256 at once in total). mode strict: unknown clients are refused, and only known Connectors and the allowed ranges reach the tunnel. A client is known when its address made an authenticated Connector API request in the last 15 minutes, or is in allowed (up to 50 IP addresses or CIDR ranges). connectors lists the known addresses. stats count since the Outlet started. A warning with code shared_address means a Connector's request came from an address many clients may share (proxy, private network, CDN), so it was not made known; add that address to allowed if the Connectors are its only clients. Change the settings with update_tunnel_guard.`,
		},
		{
			Name:   "update_tunnel_guard",
			Title:  "Update tunnel port protection",
			Method: "PUT",
			Path:   "/api/v1/security/tunnel-guard",
			Body: sObject("The whole tunnel guard setting (not the stats, connectors or warnings).", schema{
				"mode":    sEnum("limited: unknown clients are held to limits. strict: unknown clients are refused outright.", "limited", "strict"),
				"allowed": rangeList("Client addresses always admitted like known Connectors, up to 50. A Connector whose tunnel connections come from an address other than its API requests must be listed here in strict mode.", 50),
			}, "mode", "allowed"),
			Description: `Saves the tunnel port protection settings (see get_tunnel_guard) and applies them to new connections at once. Send both fields: allowed replaces the whole list. Send only {"mode", "allowed"}, not the rest of what get_tunnel_guard returned.

Strict mode can cut off Connectors whose tunnel connections don't come from the address of their API requests (several outgoing addresses, an Outlet domain behind a proxy such as Cloudflare); put those Connectors' address ranges in allowed first, or keep the admin hostname DNS-only. Addresses are normalized (host bits cleared, a single address without prefix, IPv4-mapped IPv6 as IPv4, duplicates dropped).

Answers like get_tunnel_guard. Errors: 400 invalid_tunnel_guard (a bad mode, a malformed address or range, more than 50 entries), 400 invalid_request (a field is missing or null), 503 persistence_failed.`,
			Destructive: true,
			Idempotent:  true,
		},
		{
			Name:   "get_block_rules",
			Title:  "Get block rules",
			Method: "GET",
			Path:   "/api/v1/security/block-rules",
			Description: `Returns the block rules: answers 403 to requests for public addresses whose path matches a rule, before they reach a tunnel (like Cloudflare custom rules). Answer: {"rules": [...], "hits": {"<rule id>": count}, "defaults": [...], "addresses": [...]}. rules are in the saved order; each is {"id", "name", "enabled", "ban", "hosts", "conditions": [{"operator", "value"}]} and matches when any condition matches (operators equals, starts_with, ends_with, contains, matches = RE2 regex), for the hosts it lists (empty: every public address). hits counts blocked requests per rule since the Outlet started. defaults are the current built-in presets (honeypot, hidden-files, scanners, unused-paths), independent of the saved rules, so a deleted or edited preset can be restored from them. addresses lists the public addresses a rule can be limited to.

Paths are decoded, cleaned and lowercased (with ;parameters and trailing dots or spaces dropped per segment) before matching. The admin host and the Connector API are never blocked. A rule with ban true bans the client (see list_client_bans) on its second matching request within 10 minutes; a request sent by a browser (it carries Sec-Fetch-Site or Referer) or with a valid access session or token is refused but never bans. Change the list with update_block_rules.`,
		},
		{
			Name:   "update_block_rules",
			Title:  "Replace block rules",
			Method: "PUT",
			Path:   "/api/v1/security/block-rules",
			Body:   blockRulesBody,
			Description: `Replaces the whole list of block rules and applies it at once, without a restart. Read the list with get_block_rules, change it and send back only {"rules": [...]}: leave out hits, defaults and addresses, which are refused as unknown fields. A rule you leave out is deleted, including the built-in honeypot (it stays deleted); keep the id of existing rules and omit it for a new one, and the order you send is the order stored. To restore a built-in preset, add its object from get_block_rules's defaults.

How rules work: a request to a public address is answered 403 Forbidden when the path matches any condition of an enabled rule that covers its host (hosts empty or omitted: every public address). Paths are decoded once, cleaned, lowercased and compared; matches patterns are RE2 and case-insensitive; the .well-known exception applies only to the unchanged built-in hidden-files rule. A rule with ban true also bans the client for the configured time after a second trap request within 10 minutes (update_client_ban_settings sets the time and the clients never banned); rules that ban are tried before the others. The scanners and unused-paths presets are off by default because real apps (Nextcloud, WordPress) use such paths: enable them only for addresses that don't. A rule that is too broad blocks real visitors at once, so limit hosts and test with the paths your apps use.

Limits: 50 rules, 50 conditions each, 256 KiB body. Answers like get_block_rules. Errors: 400 invalid_block_rules (an empty name, no conditions, an unknown operator, a value that is empty, too long or not a valid regex, a bad host, a duplicate or invalid id, too many rules), 400 invalid_request (rules missing, an unknown field, wrong type), 503 persistence_failed.`,
			Destructive: true,
			Idempotent:  true,
		},
		{
			Name:   "list_client_bans",
			Title:  "List banned clients",
			Method: "GET",
			Path:   "/api/v1/security/client-bans",
			Params: []mcpParam{
				queryParam("page", sInteger("Page number, from 1. Default 1.", 1, 1<<20)),
				queryParam("per_page", sInteger("Bans per page, 1 to 200. Default 20.", 1, 200)),
				queryParam("q", maxLength(sString("Only bans whose client, host or path contains this text (up to 128 characters, any case)."), 128)),
			},
			Description: `Lists the clients currently banned, newest first, with the ban settings: {"settings": {"minutes", "exempt"}, "total": n, "bans": [{"client", "rule", "host", "path", "since", "until", "hits"}]}. A ban is made when a client matches a block rule with ban true (the honeypot, for paths only scanners ask for): until it ends, every request from that client to any public address is refused with 403. client is an IPv4 address or an IPv6 /64 prefix; rule is the ID of the block rule it matched; host and path are the request that earned it; hits counts requests refused since.

Bans are kept in memory only: a restart clears them, and there are at most 65,536 (the oldest go first). settings.minutes is how long new bans last (1 to 10080) and settings.exempt the clients never banned. Release bans with release_client_bans, change the settings with update_client_ban_settings. Error: 400 invalid_ban_query (page, per_page or q out of range).`,
		},
		{
			Name:   "update_client_ban_settings",
			Title:  "Update client ban settings",
			Method: "PUT",
			Path:   "/api/v1/security/client-bans",
			Body: sObject("The whole ban setting.", schema{
				"minutes": sInteger("How long a new ban lasts, 1 to 10080 minutes (7 days). The default is 60. Bans already made keep their end time.", 1, 10080),
				"exempt":  rangeList("Clients that are never banned, up to 50. Put your own addresses here if you test trap paths with curl. Saving ends at once the bans that a listed address or range covers.", 50),
			}, "minutes", "exempt"),
			Description: `Saves how long banned clients are refused and which clients are never banned (see list_client_bans). Send both fields: exempt replaces the whole list. The duration applies to bans made from now on. A client in exempt is released at once if it was banned, which is what to use to let a locked-out person back in (or release_client_bans). Entries are normalized (a single address without prefix, host bits cleared, IPv4-mapped IPv6 as IPv4).

Answers like list_client_bans (first page). Errors: 400 invalid_client_bans (minutes out of 1 to 10080, a malformed address or range, more than 50 entries), 400 invalid_request (a field is missing or null), 503 persistence_failed.`,
			Destructive: true,
			Idempotent:  true,
		},
		{
			Name:   "release_client_bans",
			Title:  "Release banned clients",
			Method: "POST",
			Path:   "/api/v1/security/client-bans/release",
			Body: sObject("Exactly one of client or all.", schema{
				"client": sString("One banned client, as list_client_bans shows it: an IPv4 address, or an IPv6 /64 prefix such as 2001:db8:0:9::/64 (an IPv6 address stands for its /64)."),
				"all":    sBoolean("true releases every ban. Send either all: true or a client, not both."),
			}),
			Description: `Ends bans so clients can reach the public addresses again: one client by its address, or every ban with all true. Bans are kept in memory, so this changes nothing on disk; a released client that keeps asking for trap paths is banned again after two requests. If the cause is your own tests, add your address to the exempt list with update_client_ban_settings.

Answers like list_client_bans (first page). Errors: 400 invalid_request (neither client nor all, or both), 404 ban_not_found (the client isn't banned: check list_client_bans), 503 persistence_failed.`,
			Destructive: true,
		},
		{
			Name:   "get_admin_access",
			Title:  "Get the admin console IP limit",
			Method: "GET",
			Path:   "/api/v1/security/admin-access",
			Description: `Returns the IP limit of the administrators' console on the public admin address (read-only over MCP; it is changed in the console, so a key can't open the console to other addresses or shut administrators out with it). Answer: {"restricted", "allowed", "allowed_tags", "client", "client_range", "client_shared", "damaged", "lifted"}.

When restricted is true, only clients whose address is in allowed (up to 50 IP addresses or CIDR ranges) or carries one of allowed_tags (IP address book tags, see list_ip_addresses) reach the console and the admin API on the public admin address; others get 404. The Connector API, the access protection sign-in and /healthz stay open, and so do public addresses of apps and the local admin port. An empty allowed list with restricted true closes the console to the internet. client is the address this call came from when it came over a public address (null on the local admin port), client_range what adding it would add, and client_shared says that address looks shared (proxy, private network, CDN). damaged means the saved setting can't be read and the console is closed on the public address; lifted means the MEERKAT_ADMIN_IP_LIMIT=false environment setting ignores the limit.

IP address book entries that carry a tag in allowed_tags can't be changed or deleted over MCP, and no entry can be given such a tag (403 mcp_console_tag).`,
		},
		{
			Name:   "get_admin_sso",
			Title:  "Get the administrators' single sign-on",
			Method: "GET",
			Path:   "/api/v1/security/sso",
			Description: `Returns the single sign-on (OpenID Connect) settings with which administrators sign in to this console (read-only over MCP; it is changed in the console). It is separate from the access provider that visitors of protected addresses use (get_access_provider). Answer: {"enabled", "label", "issuer", "client_id", "client_secret_set", "client_secret_hint", "scopes", "groups_claim", "allowed_users", "allowed_groups", "password_login", "redirect_uri", "post_logout_redirect_uri", "available", "source", "environment"}.

Only people listed in allowed_users (emails or @domain) and/or allowed_groups (when both are set, a person must match both) can sign in that way; password_login says whether email-and-password sign-in stays available on public addresses (the local admin port always accepts passwords). source says where the settings come from: database (saved in the console), environment (set by MEERKAT_OIDC_* variables, which win over saved ones) or default; environment says whether the environment provides settings. client_secret_set tells whether a secret is stored, and client_secret_hint shows only its last 4 characters; the secret is never returned.`,
		},
	}
}
