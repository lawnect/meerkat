package outlet

// labelName is a name the Outlet checks with validation.Label: up to 63
// letters, digits, '_' or '-', starting with a letter or digit.
func labelName(description string) schema {
	return schema{"type": "string", "pattern": `^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$`, "description": description}
}

// mcpTunnelTools covers tunnels (Connectors), their categories, services,
// public addresses (routes) and the policy of an address several services
// share.
func mcpTunnelTools() []mcpTool {
	tunnelID := pathParam("id", "The tunnel's ID: 'id' of an entry in 'connectors' from list_tunnels, or of the tunnel create_tunnel returned. Not its name.")
	categoryID := pathParam("id", "The category's ID: 'id' of an entry in 'categories' from list_tunnels, or of the category create_tunnel_category returned.")
	serviceInTunnel := pathParam("service_id", "The service's ID: 'id' from list_services for this tunnel, or of the service create_service returned.")
	serviceID := pathParam("id", "The service's ID: 'id' from list_services, or of the service create_service returned.")
	target := sObject("Where the Connector reaches the app.", schema{
		"host": sString("The app's host as the Connector sees it: a Docker Compose service or container name such as app (letters, digits, '_' and '-', up to 63 characters), or a loopback address such as 127.0.0.1 for an app on the Connector's own host. Other IP addresses are refused."),
		"port": sInteger("The port the app listens on, 1 to 65535.", 1, 65535),
	}, "host", "port")
	categoryName := sString("1 to 32 characters after trimming, with at least one visible character and no control characters. Two names that read the same (ignoring case, full- and half-width forms, composed or decomposed letters and invisible characters) count as one name.")
	configChange := "A tunnel that has a token gets a new configuration revision; its Connector fetches it at the next heartbeat and reconnects, so the tunnel's other services may be briefly interrupted. A tunnel without a token only changes in the database; the token hands the services to the Connector."
	return []mcpTool{
		{
			Name:   "list_tunnels",
			Title:  "List tunnels and categories",
			Method: "GET",
			Path:   "/api/v1/connectors",
			Description: "Lists every tunnel and every category. Call it to find tunnel IDs (the console calls a Connector a tunnel). It takes no arguments and isn't paged. " +
				"Returns {connectors: [{id, name, display_name, description, category_id ('' when uncategorized), status, created_at, last_seen? (RFC 3339), version? (the Connector release from its last heartbeat)}], categories: [{id, name, created_at}] (by name)}. " +
				"status: 'draft' (no Connector has enrolled with the current token: none was issued or used yet, or issue_tunnel_token with reset=true replaced it), 'connected' (the Connector answered within the last 15 seconds), 'stale' (15 to 60 seconds ago), 'disconnected' (over 60 seconds ago, or silent since the Outlet last started). " +
				"A tunnel's services and public addresses aren't included: use list_services and list_routes. Error: persistence_failed (503).",
		},
		{
			Name:   "get_tunnel_usage",
			Title:  "Get a tunnel's recent traffic",
			Method: "GET",
			Path:   "/api/v1/connectors/{id}/usage",
			Params: []mcpParam{
				tunnelID,
				queryParam("hours", schema{"type": "integer", "enum": []int{24, 168, 720}, "description": "Length of the period in hours: 24 (default), 168 (7 days) or 720 (30 days)."}),
				queryParam("service_id", sString("Only count this service's traffic in 'hours'. 'services' still lists every service of the tunnel.")),
			},
			Description: "Returns the HTTP traffic of one tunnel's public addresses for the last 24 hours, 7 days or 30 days, by hour, with a total per service. " +
				"Counts come from Caddy's per-host metrics, collected every 15 seconds; no URLs, client IPs or headers are stored, and requests that never reached the Outlet (such as ones a CDN answered) aren't counted. " +
				"Returns {period_hours, updated_at (last collection), hours: [{hour (UTC hour start, RFC 3339), requests, request_bytes (estimated from request sizes), response_bytes (response body sizes), error_responses (HTTP 5xx)}] (one entry per hour, zeros included, oldest first), " +
				"services: [{service_id, name, requests, request_bytes, response_bytes, error_responses}] (totals over the period for every service of the tunnel)}. " +
				"The traffic of an address shared by several services is counted on the first service in its failover order. Per-route history is kept for 30 days. " +
				"Errors: connector_not_found (404), invalid_usage_period (400: hours isn't 24, 168 or 720), persistence_failed (503).",
		},
		{
			Name:   "create_tunnel",
			Title:  "Create a tunnel",
			Method: "POST",
			Path:   "/api/v1/connectors",
			Body: sObject("The new tunnel.", schema{
				"name":        labelName("The tunnel's name: up to 63 letters, digits, '_' or '-', starting with a letter or digit, unique among tunnels. It can't be changed later; display_name (update_tunnel) is the label the console shows."),
				"description": sString("Optional note for administrators, up to 500 characters (line breaks allowed, other control characters not)."),
				"category_id": sString("Optional category to file the tunnel under: an ID from list_tunnels."),
			}, "name"),
			Description: "Creates a tunnel: the record for one Connector, the program that runs next to your apps and opens an outbound connection to this Outlet. " +
				"It changes nothing publicly. The tunnel starts as 'draft' with no services, addresses or token. " +
				"Next: create_service for each app, issue_tunnel_token and hand the token to whoever runs the Connector, and create_route to publish an address. " +
				"The name is fixed because the Connector enrolls under it and the install command uses it. " +
				"Returns HTTP 201 and {id, name, display_name, description, category_id, status: 'draft', created_at}. " +
				"Errors: invalid_connector (400: bad name), invalid_description (400), category_not_found (404), connector_name_taken (409).",
		},
		{
			Name:   "update_tunnel",
			Title:  "Update a tunnel's label, note or category",
			Method: "PATCH",
			Path:   "/api/v1/connectors/{id}",
			Params: []mcpParam{tunnelID},
			Body: func() schema {
				s := sObject("The fields to change; send at least one. Omitted fields stay as they are.", schema{
					"description":  sString("The note for administrators, up to 500 characters; an empty string clears it."),
					"display_name": sString("The label the console shows, up to 64 characters, no control characters; an empty string shows the tunnel's name again."),
					"category_id":  sString("The category to file the tunnel under (an ID from list_tunnels); an empty string takes it out of its category."),
				})
				s["minProperties"] = 1
				return s
			}(),
			Description: "Changes the console-only fields of a tunnel: its note (description), the label shown in the console (display_name) and its category. " +
				"Whatever is sent is saved together in one write, or not at all. The tunnel's name can't be changed. " +
				"None of these fields reaches the Connector or touches routing, so nothing is interrupted. " +
				"Returns {id} plus the fields that were saved (as normalized: trimmed). " +
				"Errors: invalid_request (400: none of the three fields was sent), invalid_description (400), invalid_display_name (400), connector_not_found (404), category_not_found (404).",
			Idempotent: true,
		},
		{
			Name:   "delete_tunnel",
			Title:  "Delete a tunnel",
			Method: "DELETE",
			Path:   "/api/v1/connectors/{id}",
			Params: []mcpParam{tunnelID},
			Description: "Deletes a tunnel together with all of its services and public addresses (routes). Unlike delete_service, it doesn't require the routes to be removed first. " +
				"The Connector is cut off and its run token stops working. Every address of the tunnel stops answering (404), except addresses shared with a service of another tunnel, which carry on with the remaining targets. " +
				"The name and hostnames can be used again afterwards. This can't be undone: recreating means create_tunnel, create_service, create_route and a new issue_tunnel_token, and the Connector must be reinstalled with the new token. " +
				"Returns HTTP 204 with no body. " +
				"Errors: connector_not_found (404), persistence_failed, tunnel_reconcile_failed or proxy_reconcile_failed (503).",
			Destructive: true,
			Idempotent:  true,
		},
		{
			Name:   "create_tunnel_category",
			Title:  "Create a tunnel category",
			Method: "POST",
			Path:   "/api/v1/connector-categories",
			Body: sObject("The new category.", schema{
				"name": categoryName,
			}, "name"),
			Description: "Creates a category: a one-level folder the console groups tunnels under. A tunnel is in at most one category or none. Categories only organize the console; they don't affect routing or the Connectors. " +
				"There can be at most 50. File tunnels in it with update_tunnel or create_tunnel (category_id). " +
				"Returns HTTP 201 and {id, name, created_at}; the name is stored trimmed and in composed (NFC) form. " +
				"Errors: invalid_category_name (400), category_name_taken (409: a name that reads the same exists), too_many_categories (409), persistence_failed (503).",
		},
		{
			Name:   "rename_tunnel_category",
			Title:  "Rename a tunnel category",
			Method: "PATCH",
			Path:   "/api/v1/connector-categories/{id}",
			Params: []mcpParam{categoryID},
			Body: sObject("The new name.", schema{
				"name": categoryName,
			}, "name"),
			Description: "Renames a category; its tunnels stay in it and keep their category_id. The name follows the rules of create_tunnel_category: 1 to 32 characters, trimmed, and not reading the same as another category's name. " +
				"Categories are only a console grouping, so nothing about routing or the Connectors changes. Renaming a category to a name that reads the same as its current one (for example a different case) is allowed. " +
				"Returns {id, name, created_at}. " +
				"Errors: invalid_category_name (400), category_not_found (404: see list_tunnels for the IDs), category_name_taken (409: another category's name reads the same), persistence_failed (503).",
			Idempotent: true,
		},
		{
			Name:   "delete_tunnel_category",
			Title:  "Delete a tunnel category",
			Method: "DELETE",
			Path:   "/api/v1/connector-categories/{id}",
			Params: []mcpParam{categoryID},
			Description: "Deletes a category. Its tunnels are not deleted: they stay as they are and become uncategorized (category_id ''). " +
				"Categories only group tunnels in the console, so routing, services, addresses and Connectors are unaffected. " +
				"The category itself can't be restored; create_tunnel_category makes a new one with a new ID, and update_tunnel files tunnels in it again. " +
				"Returns {id}. Errors: category_not_found (404: see list_tunnels for the IDs), persistence_failed (503).",
			Destructive: true,
			Idempotent:  true,
		},
		{
			Name:   "list_services",
			Title:  "List a tunnel's services",
			Method: "GET",
			Path:   "/api/v1/connectors/{id}/services",
			Params: []mcpParam{tunnelID},
			Description: "Lists the services of one tunnel. A service is one app the tunnel reaches: a name plus a target (host and port the Connector dials, such as app:3000). A service isn't public until it has a route (create_route). " +
				"Returns {services: [{id, connector_id, name, protocol ('http'), target {host, port}, enabled, observed_status, created_at, updated_at}]}, newest first. " +
				"observed_status says whether the app is reachable through the tunnel: 'connected' (the Connector reached the app and traffic flows), 'connecting' (being checked or starting), 'error' (the app's checks fail, for example the host doesn't resolve), 'stale' or 'disconnected' (the Connector isn't reporting), 'unknown' (not checked yet, for instance right after a change or before a token was issued). " +
				"Errors: connector_not_found (404), persistence_failed (503).",
		},
		{
			Name:   "create_service",
			Title:  "Create a service on a tunnel",
			Method: "POST",
			Path:   "/api/v1/connectors/{id}/services",
			Params: []mcpParam{tunnelID},
			Body: sObject("The new service.", schema{
				"name":     labelName("The service's name: up to 63 letters, digits, '_' or '-', starting with a letter or digit, unique within the tunnel."),
				"protocol": sEnum("Only 'http' exists.", "http"),
				"target":   target,
			}, "name", "protocol", "target"),
			Description: "Registers an app on a tunnel: a service with a name and a target the Connector dials. Creating it doesn't make it public; add create_route for each address. " +
				"A tunnel can hold several services, but within one tunnel the host and port pair (host compared without regard to case) must be unique. To publish one app at several addresses, give its service several routes. " +
				"Only Compose service names, container names or loopback addresses are accepted as host, so an app outside the Connector's Docker network or host can't be targeted. " +
				configChange + " " +
				"Returns HTTP 201 and the service {id, connector_id, name, protocol, target, enabled, observed_status: 'unknown', created_at, updated_at}. " +
				"Errors: connector_not_found (404), invalid_service (400: bad name, protocol or target), service_name_taken (409), service_target_taken (409), " +
				"tunnel_runtime_unconfigured (503: the Connector configuration couldn't take it; the service was rolled back), tunnel_reconcile_failed, proxy_reconcile_failed or persistence_failed (503).",
		},
		{
			Name:   "update_service_target",
			Title:  "Change a service's target",
			Method: "PATCH",
			Path:   "/api/v1/connectors/{id}/services/{service_id}",
			Params: []mcpParam{tunnelID, serviceInTunnel},
			Body: sObject("The new target.", schema{
				"target": target,
			}, "target"),
			Description: "Changes the host and port the Connector dials for a service. The name and the service's routes stay. " +
				"The new pair must be unique within the tunnel. When the target really changes, the service's observed status resets and its public addresses are held until the Connector reports the new target answering, so traffic to it can fail briefly. " +
				configChange + " " +
				"Returns the service {id, connector_id, name, protocol, target, enabled, observed_status, created_at, updated_at}. " +
				"Errors: invalid_service (400: bad target), service_not_found (404: no such service on this tunnel), service_target_taken (409: another service of the tunnel has it), proxy_reconcile_failed or persistence_failed (503).",
			Destructive: true,
			Idempotent:  true,
		},
		{
			Name:   "delete_service",
			Title:  "Delete a service",
			Method: "DELETE",
			Path:   "/api/v1/connectors/{id}/services/{service_id}",
			Params: []mcpParam{tunnelID, serviceInTunnel},
			Description: "Deletes a service from a tunnel. The service must have no routes: delete them first with delete_route (list_routes shows them). The Connector stops tunnelling the app. " +
				configChange + " " +
				"Returns HTTP 204 with no body. " +
				"Errors: service_not_found (404), service_has_routes (409: delete the routes first), tunnel_reconcile_failed, proxy_reconcile_failed or persistence_failed (503).",
			Destructive: true,
			Idempotent:  true,
		},
		{
			Name:   "list_routes",
			Title:  "List a service's public addresses",
			Method: "GET",
			Path:   "/api/v1/services/{id}/routes",
			Params: []mcpParam{serviceID},
			Description: "Lists the public addresses (routes) of one service. A route makes https://<hostname> reach the service through its tunnel. " +
				"Returns {routes: [{id, service_id, kind ('http'), hostname, enabled, desired_revision, applied_revision, last_error?, created_at, updated_at, priority, address_mode, address_sticky, address_backends}]}, newest first. " +
				"Several services, on one tunnel or different ones, can share a hostname: address_backends is how many do, priority is this route's place in the failover order (lower is first), address_mode is 'failover' (every request goes to the first healthy target) or 'balance' (requests are spread over the healthy targets), and address_sticky keeps a client IP on one target while balancing. " +
				"Change these with update_address_policy; the routes of the other services on a shared address are listed under those services. " +
				"Errors: service_not_found (404), persistence_failed (503).",
		},
		{
			Name:   "create_route",
			Title:  "Publish a service at a public address",
			Method: "POST",
			Path:   "/api/v1/services/{id}/routes",
			Params: []mcpParam{serviceID},
			Body: sObject("The public address.", schema{
				"hostname": sString("The public hostname, lowercase, below a registered domain (for example app.example.com for the domain example.com). Not the domain itself and not the management host (admin_hostname); see get_outlet for the domains."),
				"shared":   sBoolean("Set true to add this service as another target of an address that another service already uses. Without it, an address in use is refused. Default false."),
			}, "hostname"),
			Description: "Publishes a service at a public hostname: from then on https://<hostname> is routed to the service through its tunnel, once the Connector is connected and the app answers. " +
				"Meerkat creates no DNS record: in 'wildcard' mode an existing * record already covers the name, in 'hosts' mode (get_outlet shows modes) add a record pointing at the Outlet, and check it with check_domain_dns. The certificate is issued automatically on the first HTTPS request. " +
				"The address is open to anyone on the internet unless an access policy protects it. " +
				"With shared true and the hostname already used by other services, this service joins it as the last target, and the address's failover/balance policy (update_address_policy) decides who gets requests. A service can have a hostname only once. " +
				"Returns HTTP 201 and the route {id, service_id, kind, hostname, enabled, priority, address_mode, address_backends, ...}. " +
				"Errors: service_not_found (404), invalid_route (400: hostname isn't a valid lowercase name below a registered domain, or is the management host), hostname_taken (409: in use, by this service or, without shared, by another), proxy_reconcile_failed or persistence_failed (503).",
		},
		{
			Name:   "delete_route",
			Title:  "Remove a public address from a service",
			Method: "DELETE",
			Path:   "/api/v1/services/{id}/routes/{route_id}",
			Params: []mcpParam{
				serviceID,
				pathParam("route_id", "The route's ID: 'id' from list_routes for this service, or of the route create_route returned."),
			},
			Description: "Removes one route: the service stops being served at that hostname. When other services share the address, they keep serving it; when this was the last one, the address stops answering (404) and its failover/balance policy is deleted. " +
				"The service, its tunnel and the other routes are untouched. DNS records are yours to remove. " +
				"Returns HTTP 204 with no body. " +
				"Errors: route_not_found (404: no such route on this service), proxy_reconcile_failed or persistence_failed (503).",
			Destructive: true,
			Idempotent:  true,
		},
		{
			Name:   "update_address_policy",
			Title:  "Set how a shared address spreads requests",
			Method: "PUT",
			Path:   "/api/v1/addresses/{hostname}",
			Params: []mcpParam{pathParam("hostname", "The public hostname, such as app.example.com: the 'hostname' of the routes that share it (list_routes).")},
			Body: sObject("The policy and the order of the address's routes.", schema{
				"mode":   sEnum("'failover': every request goes to the first healthy target in 'order'. 'balance': requests are spread over the healthy targets in turn.", "failover", "balance"),
				"sticky": sBoolean("With 'balance', send a client IP to the same target while it stays healthy, for apps that keep sessions in memory. Ignored (stored as false) with 'failover'. Default false."),
				"order": sArray("The IDs of every route that uses this hostname, each exactly once, in failover order (first is tried first). The routes of services on other tunnels count too; address_backends in list_routes says how many there are.",
					sString("A route ID."), 0),
				"current": sObject("Optional guard: the mode, sticky flag and order as you read them. If another change was made since, the call is refused with address_changed instead of overwriting it.", schema{
					"mode":   sEnum("The mode you read.", "failover", "balance"),
					"sticky": sBoolean("The sticky flag you read."),
					"order":  sArray("The route IDs in the order you read.", sString("A route ID."), 0),
				}, "mode", "order"),
			}, "mode", "order"),
			Description: "Sets how requests for one public hostname are spread over the services that share it, and their failover order. It matters only when several services use the hostname (see address_backends in list_routes); with one service it just stores the setting. " +
				"A target takes requests only while its tunnel is connected and the app passes both the Outlet's and the Connector's checks. 'failover' uses the first such target in 'order'; 'balance' takes turns, and with sticky a client IP keeps its target. A request that couldn't reach its target is retried on the next one only when that is safe (never once a target has answered). " +
				"'order' replaces the previous order and must list all of the address's route IDs. The change takes effect straight away; nothing else changes, and it is audited. " +
				"Returns HTTP 204 with no body. " +
				"Errors: invalid_address_policy (400: unknown mode, or order isn't exactly the address's route IDs), address_not_found (404: no route uses the hostname), address_changed (409: 'current' no longer matches; read list_routes again), persistence_failed (503).",
			Idempotent: true,
		},
		{
			Name:   "issue_tunnel_token",
			Title:  "Issue a tunnel's run token",
			Method: "POST",
			Path:   "/api/v1/connectors/{id}/enrollment-tokens",
			Params: []mcpParam{
				tunnelID,
				queryParam("reset", sBoolean("Set true to replace the token of a tunnel whose Connector has already enrolled. Without it such a tunnel is refused with already_enrolled. Default false.")),
			},
			Description: "Issues the run token that lets a Connector enroll as this tunnel. The token is shown only in this answer and only its hash is kept: treat it as a secret and give it only to whoever runs the Connector. " +
				"It stays valid until replaced or the tunnel is deleted, and the same token is reused whenever the container is recreated. " +
				"The console wraps it into the install code passed to the Connector as MEERKAT_INSTALL_CODE (base64url of {\"v\":1,\"outlet\":\"https://<admin_hostname>\",\"name\":\"<tunnel name>\",\"token\":\"<token>\"}) for 'connect' in the Meerkat image. " +
				"Calling it again before the Connector has enrolled replaces the earlier token. After enrollment it needs reset=true, which replaces the token, rotates the services' tunnel secrets and disconnects the running Connector until it is restarted with the new token. " +
				"Services created earlier are handed to the Connector now; it will serve the tunnel's addresses once it connects and the apps answer. " +
				"Returns HTTP 201 and {token, services: [...]}. " +
				"Errors: connector_not_found (404), already_enrolled (409: pass reset=true to replace it), tunnel_runtime_unconfigured (503: the Outlet has no usable tunnel address or server key), tunnel_reconcile_failed or persistence_failed (503).",
			Destructive: true,
		},
	}
}
