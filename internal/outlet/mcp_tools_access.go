package outlet

// minItems adds a lower bound to an array schema.
func minItems(s schema, n int) schema {
	s["minItems"] = n
	return s
}

// accessHosts is the hosts list of a policy or an access token.
func accessHosts(subject string) schema {
	return minItems(sArray("Public addresses "+subject+" applies to: lowercase hostnames such as app.example.com or wildcards such as *.example.com (every name under example.com, not example.com itself). 1 to 100 entries. get_access_policies and list_access_tokens return the existing public addresses in their addresses field.",
		sString("A hostname or *.hostname."), 100), 1)
}

func mcpAccessTools() []mcpTool {
	providerBody := sObject("The whole access provider. A get_access_provider answer can't be sent back as is: leave out client_secret_set, client_secret_hint, redirect_uri and available.", schema{
		"enabled":   sBoolean("true turns sign-in through the provider on. Needs issuer and client_id. While it is off, allow policies let nobody in."),
		"issuer":    sString("The provider's issuer URL: https, no query or fragment, up to 256 characters (a trailing / is dropped). Empty while the provider is off and unset."),
		"client_id": sString("The client ID registered at the provider for this Outlet; no spaces, up to 256 characters. Empty while the provider is off and unset."),
		"client_secret": sString("The client secret, write-only: omit it or send an empty string to keep the stored secret. No spaces, up to 1024 characters. " +
			"Never needed when only other fields change."),
		"scopes":       sArray("OAuth scopes to request, up to 200, each without spaces and up to 64 characters. openid is added when missing. Add the scope your provider needs to send groups.", sString("A scope such as email."), 200),
		"groups_claim": sString("The ID-token claim that lists the person's groups, up to 64 characters; empty means groups."),
		"session_hours": sInteger("How long a sign-in lasts on a protected address, 1 to 720 hours; 0 means the default, 24. "+
			"Fewer hours than before signs everyone out.", 0, 720),
	}, "enabled", "issuer", "client_id", "scopes", "groups_claim", "session_hours")

	const tokenID = "ID of the access token, the id field of list_access_tokens or of create_access_token's token."

	tokenScope := schema{
		"name":   sString("A label for the token, 1 to 64 characters without control characters. Shown to the app in X-Meerkat-Access-Service when the token lets a request in."),
		"hosts":  accessHosts("the token"),
		"ranges": sArray("Client addresses the token works from, as CIDR ranges or single addresses (IPv4 or IPv6; saved as /32 or /128 ranges), up to 50. An empty list means from any address.", sString("An IP address or CIDR range."), 50),
	}

	return []mcpTool{
		{
			Name:   "get_access_provider",
			Title:  "Get the access provider",
			Method: "GET",
			Path:   "/api/v1/security/access-provider",
			Description: `Returns the access provider: the OpenID Connect client (Google Workspace, Okta, Keycloak and the like) that people sign in with to reach public addresses protected by access policies. It is separate from the administrators' single sign-on, and the people it signs in never reach this console.

Answer fields: enabled; issuer (https URL); client_id; client_secret_set (true when a secret is stored) with client_secret_hint (its last 4 characters; the secret itself is never returned); scopes; groups_claim (the ID-token claim that lists a person's groups); session_hours (how long a sign-in lasts, 1 to 720); redirect_uri (register exactly this URI with the provider, one URI serves every protected address); available (false until the Outlet has an admin address to build redirect_uri from).

While the provider is off, policies with action allow let nobody in, even people already signed in; bypass policies keep working. Change it with update_access_provider; check an issuer with test_access_provider.`,
		},
		{
			Name:   "update_access_provider",
			Title:  "Update the access provider",
			Method: "PUT",
			Path:   "/api/v1/security/access-provider",
			Body:   providerBody,
			Description: `Saves the access provider (see get_access_provider) and applies it at once. It replaces the whole setting: send every field, with only your change applied, except the secret, which is kept when client_secret is omitted or empty. Do not send the read-only fields get_access_provider returns (client_secret_set, client_secret_hint, redirect_uri, available): the request is refused as invalid_request.

Turning it on (enabled true) needs an https issuer and a client_id. Register the redirect_uri that get_access_provider returns with the provider first. Changing the issuer or client_id, or lowering session_hours, ends every sign-in on protected addresses; a new secret, other scopes or groups_claim, or more hours keep them. Turning the provider off makes allow policies let nobody in.

Answers the saved provider like get_access_provider. Errors: 400 invalid_request (a required field is missing, a wrong type or an unknown field), 400 invalid_access_provider (not https, enabled without issuer or client_id, a value out of range or with spaces), 503 persistence_failed.`,
			Destructive: true,
			Idempotent:  true,
		},
		{
			Name:   "test_access_provider",
			Title:  "Test an access provider issuer",
			Method: "POST",
			Path:   "/api/v1/security/access-provider/test",
			Body:   sObject("", schema{"issuer": sString("The issuer URL to check: https, no query or fragment, up to 256 characters.")}, "issuer"),
			Description: `Fetches the OpenID Connect discovery document of an issuer from the Outlet (a request leaves the server, with a 10-second limit), so a typo shows before anyone tries to sign in. Nothing is saved. Use it before update_access_provider with a new issuer.

Answers {"authorization_endpoint": "..."} when the issuer answers. Errors: 400 invalid_issuer (not an https URL without query or fragment), 502 provider_unreachable (no discovery document at the issuer: wrong address, provider down, or not an OpenID Connect issuer), 400 invalid_request.`,
			Idempotent: true,
		},
		{
			Name:   "revoke_access_sessions",
			Title:  "Sign everyone out of protected addresses",
			Method: "POST",
			Path:   "/api/v1/security/access/sessions/revoke",
			Description: `Ends every sign-in on every protected public address by replacing the session key: everyone who signed in through the access provider has to sign in again on their next request. Use it after removing someone from a policy's allowed users or groups, or when a session may have leaked. It does not affect access tokens, administrators' console sessions, or bypass policies.

Takes effect at once and can't be undone. Answers 204 with no body. Error: 503 persistence_failed.`,
			Destructive: true,
		},
		{
			Name:   "get_access_policies",
			Title:  "Get access policies",
			Method: "GET",
			Path:   "/api/v1/security/access-policies",
			Description: `Returns the access policies that protect public addresses, in the order they are checked: {"policies": [...], "addresses": [...], "revision": "...", "damaged": true when present}. addresses lists the public addresses a policy can name. revision names this exact list; send it back to update_access_policies to be refused if someone changed the list meanwhile. damaged means the saved policies no longer pass the checks and what they name is closed (nobody gets in) until they are fixed and saved again; the policies shown are what could be read.

Each policy: id, name, enabled, action (allow = sign in and be on the policy's list, bypass = anyone without signing in, block = nobody, 403), hosts, conditions (each {field, operator, not, values}; field is path, method, client_ip or token), and for allow policies allow_everyone, allowed_users, allowed_groups, allow_admins. The first enabled policy whose hosts and conditions all match a request decides it; a request no policy covers reaches the app unprotected. The full rules are in update_access_policies. Related: get_access_provider (sign-in), list_access_tokens, list_ip_addresses (tags for client_ip conditions).`,
		},
		{
			Name:   "update_access_policies",
			Title:  "Replace access policies",
			Method: "PUT",
			Path:   "/api/v1/security/access-policies",
			Body: sObject("The whole policy list, in evaluation order.", schema{
				"policies": sArray("Every policy to keep, first checked first, up to 100. A policy left out is deleted. Start from what get_access_policies returned and keep the id of existing policies; a policy without id is new.", sObject("One policy.", schema{
					"id":      sString("The ID of an existing policy as get_access_policies returned it; omit it for a new policy (an ID is made). Up to 32 characters: letters, digits, - and _."),
					"name":    sString("A name, 1 to 64 characters without control characters."),
					"enabled": sBoolean("true applies the policy. Omitting it means false: the policy is saved but does nothing, so always send it."),
					"action":  sEnum("allow (the default when omitted): the visitor signs in through the access provider and must be allowed by the fields below. bypass: anyone, no sign-in. block: nobody, answered 403.", "allow", "bypass", "block"),
					"hosts":   accessHosts("the policy"),
					"conditions": sArray("Conditions that must all hold for the policy to cover a request, up to 20. An empty list covers every request to hosts. Always send the list.", sObject("One condition.", schema{
						"field": sEnum("What is compared: path = the request path, method = the HTTP method, client_ip = the client's IP address, token = the access token the request sent.", "path", "method", "client_ip", "token"),
						"operator": sEnum("path: equals, starts_with, ends_with, contains or matches (RE2 regular expression). method and client_ip: in. token: any (the request carries a valid access token; values must be empty) or in (the token is one of values).",
							"equals", "starts_with", "ends_with", "contains", "matches", "in", "any"),
						"not": sBoolean("true turns the condition around: it then holds when none of the values matches. Always send it."),
						"values": sArray("Alternatives, the condition holds when any matches. path: 1 to 50 values, up to 512 bytes each, compared decoded (write /files/100%, not /files/100%25); a value that isn't a regex must not contain a %XX escape or a ;. equals and starts_with values begin with /. "+
							"method: GET, POST, PUT, PATCH, DELETE or OPTIONS (any case; GET includes HEAD). client_ip: IP address book tags that exist (at most 20, see list_ip_addresses) and IP addresses or CIDR ranges (at most 50). token: with operator in, access token IDs from list_access_tokens (at most 100); with operator any, an empty list.",
							sString("A value."), 0),
					}, "field", "operator", "not", "values"), 20),
					"allow_everyone": sBoolean("allow only: let in everyone the access provider signs in. Clears allowed_users, allowed_groups and allow_admins."),
					"allowed_users":  sArray("allow only: email addresses or @domain entries (lowercased on saving), up to 200. A person must match the users list and the groups list when both are set.", sString("An email address or @domain."), 200),
					"allowed_groups": sArray("allow only: groups from the ID token (the provider's groups_claim), up to 200, each up to 256 bytes. Groups apply from a person's next sign-in.", sString("A group name."), 200),
					"allow_admins":   sBoolean("allow only: also let in anyone whose verified email is a Meerkat administrator's."),
				}, "name", "hosts", "conditions"), 100),
				"revision": sString("Optional: the revision get_access_policies returned. When the list changed since, nothing is saved and the answer is 409 access_policies_changed."),
			}, "policies"),
			Description: `Replaces the whole list of access policies, which protect public addresses (like Cloudflare Access) and applies it at once. Read the list with get_access_policies, change it, and send all of it back in the order you want it checked, with the revision it returned so that a change made in the console meanwhile is not overwritten; a policy you leave out is deleted. A mistake can lock real visitors out or leave an address open.

How it decides: a policy covers a request when the request's host matches one of the policy's hosts and every condition holds (no conditions: every request to its hosts). Policies are checked from the top and the first enabled policy that covers a request decides it; requests that no policy covers reach the app with no protection. To protect an app except a few paths, put bypass policies for those paths above an allow policy without conditions. A policy that comes after one covering all of its requests never applies.

Actions: allow lets in, after signing in through the access provider (get_access_provider; while it is off allow policies let nobody in), allow_everyone, or the people allowed_users (emails or @domain) and allowed_groups name (both lists set: both must match), plus allow_admins for Meerkat administrators' verified emails; an allow policy that names nobody is refused. bypass lets anyone in without signing in, block answers 403 to everybody; for these two the allow_* fields are cleared. The app receives the person's email in X-Meerkat-Access-Email.

Conditions {field, operator, not, values} hold when any value matches (with not true: when none does); all four keys are required. path compares the decoded request path. Paths a policy opens up (a bypass policy's paths, and paths an allow or block policy leaves out with not true) are compared exactly, case included, so equals and starts_with values begin with / and have no backslash or empty, . or .. segment, and a request whose path an app could read two ways never matches them; other path conditions are compared broadly as block rules do (lowercased, cleaned). A single-page app changes screens without a request, so protect all paths of such an app and bypass only what clients call. method takes GET, POST, PUT, PATCH, DELETE, OPTIONS. client_ip compares the client address with IP address book tags (list_ip_addresses) and ranges. token any/in matches requests that sent a valid access token (list_access_tokens), which clients send as X-Meerkat-Access-Token: <value>; a token condition without not makes the policy the one that takes that token (a bypass policy lets the token through, allow needs the token and a sign-in). Requests that don't meet a client_ip or token condition fall through to the policies below, so keep a policy without conditions underneath (for example block) or they pass unchecked.

Limits: 100 policies, 20 conditions each. Answers the saved list like get_access_policies. Errors: 400 invalid_request (a required key is missing, an unknown field, wrong type), 400 access_policies_outdated (fields from before conditions: all_paths, methods, require_token, tokens, ip_tags, ip_ranges), 400 invalid_access_policies (a value out of range or not allowed, an unknown tag or token ID, an allow policy naming nobody, a duplicate ID), 409 access_policies_changed (revision is stale), 409 ip_addresses_damaged (tags can't be checked), 503 persistence_failed.`,
			Destructive: true,
			Idempotent:  true,
		},
		{
			Name:        "list_access_tokens",
			Title:       "List access tokens",
			Method:      "GET",
			Path:        "/api/v1/security/access-tokens",
			Description: `Lists the access tokens: credentials for scripts, CI and other services that can't sign in, so they can pass policies that require a token. Answer: {"tokens": [...], "addresses": [...]}, oldest first. Each token: id (use it in access policy token conditions and in update_access_token or delete_access_token), name, hosts, ranges (client addresses it works from; empty means any), created_at, expires_at ("" means never), last_used_at ("" means never used) and policies (the policies that take it, by id and name). addresses lists the public addresses a token can be limited to. The token's value is never shown here, only once when create_access_token makes it. Clients send the value in the X-Meerkat-Access-Token header; it counts only on the token's hosts, from its ranges, until it expires.`,
		},
		{
			Name:   "create_access_token",
			Title:  "Create an access token",
			Method: "POST",
			Path:   "/api/v1/security/access-tokens",
			Body: sObject("The new token.", schema{
				"name":   tokenScope["name"],
				"hosts":  tokenScope["hosts"],
				"ranges": tokenScope["ranges"],
				"expires_days": sInteger("How many days the token works, up to 3650; 0 means it never expires. "+
					"The console's default is 90.", 0, 3650),
			}, "name", "hosts", "ranges", "expires_days"),
			Description: `Creates an access token and answers 201 {"token": {...}, "value": "<id>.<secret>"}. The value is shown only this once and can't be read again: hand it to the person who needs it right away. The client sends it in the header X-Meerkat-Access-Token: <value> to the addresses in hosts, from the client addresses in ranges, until it expires.

A token does nothing until an access policy has a token condition for it (field token, operator in with its id, or any): usually a bypass policy with a path condition above an allow policy without conditions (see update_access_policies). The app receives the token's name in X-Meerkat-Access-Service, never the value. At most 100 tokens.

Errors: 400 invalid_request (a required field is missing), 400 invalid_access_token (a bad name, host or range, expires_days out of 0 to 3650, or 100 tokens already exist), 503 persistence_failed.`,
		},
		{
			Name:   "update_access_token",
			Title:  "Update an access token",
			Method: "PUT",
			Path:   "/api/v1/security/access-tokens/{id}",
			Params: []mcpParam{pathParam("id", tokenID)},
			Body:   sObject("The token's name and where it works. Replaces the previous values.", tokenScope, "name", "hosts", "ranges"),
			Description: `Changes an access token's name and where it works (hosts and ranges). The value and the expiry stay, so clients keep using the same value. Send all three fields: ranges [] means from any client address. Narrowing the scope cuts off clients outside it at once.

Answers the token like list_access_tokens shows it. Errors: 404 access_token_not_found (no token with that id: list_access_tokens), 400 invalid_access_token (a bad name, host or range), 400 invalid_request, 503 persistence_failed.`,
			Destructive: true,
			Idempotent:  true,
		},
		{
			Name:   "delete_access_token",
			Title:  "Delete an access token",
			Method: "DELETE",
			Path:   "/api/v1/security/access-tokens/{id}",
			Params: []mcpParam{pathParam("id", tokenID)},
			Description: `Deletes an access token; clients holding its value stop passing at once, and it can't be restored (create a new one). A token that an access policy names by ID can't be deleted: take it out of the policy's token condition first (update_access_policies); policies that accept any token don't hold it back. Answers 204 with no body.

Errors: 404 access_token_not_found, 409 access_token_in_use (a policy names it; list_access_tokens shows which in policies), 503 persistence_failed.`,
			Destructive: true,
			Idempotent:  true,
		},
		{
			Name:        "list_ip_addresses",
			Title:       "List the IP address book",
			Method:      "GET",
			Path:        "/api/v1/security/ip-addresses",
			Description: `Lists the IP address book: named client addresses that access policies can refer to by tag instead of by raw address, so moving an office means editing one entry. Answer: {"entries": [{"id", "range", "note", "tags"}], "tags": [{"name", "count", "policies", "admin_access"}], "damaged": bool}. tags counts the entries per tag, the names of the access policies that use the tag, and whether the administrators' console IP limit (get_admin_access) uses it (admin_access true). damaged true means the stored book couldn't be read: it shows empty and tags match no address, so tag-based policies fail closed until the book is saved again. Use an entry's id with update_ip_address and delete_ip_address.`,
		},
		{
			Name:   "create_ip_address",
			Title:  "Add an IP address book entry",
			Method: "POST",
			Path:   "/api/v1/security/ip-addresses",
			Body: sObject("The new entry.", schema{
				"range": sString("An IPv4 or IPv6 address or a CIDR range such as 203.0.113.0/24. Each range can appear once in the book."),
				"note":  sString("Whose address it is, up to 100 characters without control characters; may be empty."),
				"tags": sArray("Up to 10 tags, each 1 to 32 characters, without commas or control characters, and not looking like an IP address or range. Compared without regard to case; the first spelling in the book is kept.",
					sString("A tag such as office."), 10),
			}, "range", "note", "tags"),
			Description: `Adds an entry to the IP address book and applies it at once to the access policies and the console limit that use its tags. Answers 201 with the entry. Up to 500 entries.

Errors: 400 invalid_ip_address (bad range, note or tags), 409 ip_address_taken (an entry has this range already), 409 ip_addresses_full (500 entries), 409 admin_access_locks_out (called from a public address, and the change would shut the caller out of the console), 403 mcp_console_tag (the entry would carry a tag the console IP limit uses, which only the console may change), 400 invalid_request, 503 persistence_failed.`,
		},
		{
			Name:   "update_ip_address",
			Title:  "Update an IP address book entry",
			Method: "PUT",
			Path:   "/api/v1/security/ip-addresses/{id}",
			Params: []mcpParam{pathParam("id", "ID of the entry, the id field of list_ip_addresses or of create_ip_address.")},
			Body: sObject("The entry's range, note and tags. Replaces the previous values.", schema{
				"range": sString("An IPv4 or IPv6 address or a CIDR range such as 203.0.113.0/24. Each range can appear once in the book."),
				"note":  sString("Whose address it is, up to 100 characters without control characters; may be empty."),
				"tags": sArray("Up to 10 tags, each 1 to 32 characters, without commas or control characters, and not looking like an IP address or range. Send every tag the entry should keep.",
					sString("A tag such as office."), 10),
			}, "range", "note", "tags"),
			Description: `Replaces an entry's range, note and tags and applies it at once to the access policies and the console limit that use its tags. Send all three fields; the entry keeps its id. Answers the entry.

A tag that an access policy or the console IP limit uses must keep at least one entry: taking it off the last one is refused. Over MCP, an entry that carries a tag the administrators' console IP limit uses can't be changed, and no entry can be given such a tag (get_admin_access shows allowed_tags); that is done in the console.

Errors: 404 ip_address_not_found, 400 invalid_ip_address, 409 ip_address_taken (another entry has this range), 409 ip_tag_in_use, 409 admin_access_locks_out, 403 mcp_console_tag, 400 invalid_request, 503 persistence_failed.`,
			Destructive: true,
			Idempotent:  true,
		},
		{
			Name:   "delete_ip_address",
			Title:  "Delete an IP address book entry",
			Method: "DELETE",
			Path:   "/api/v1/security/ip-addresses/{id}",
			Params: []mcpParam{pathParam("id", "ID of the entry, the id field of list_ip_addresses.")},
			Description: `Deletes an IP address book entry and applies it at once: policies that name one of its tags stop matching its addresses. A tag that an access policy or the console IP limit uses must keep at least one entry, so deleting the last entry with such a tag is refused. Over MCP, an entry that carries a tag the administrators' console IP limit uses can't be deleted. Answers 204 with no body.

Errors: 404 ip_address_not_found, 409 ip_tag_in_use (the tag is used by a policy; list_ip_addresses shows which), 409 admin_access_locks_out, 403 mcp_console_tag (the entry carries a console tag), 503 persistence_failed.`,
			Destructive: true,
			Idempotent:  true,
		},
	}
}
