package outlet

// mcpAlertTools are the alert settings and the alert rules. The Telegram bot
// itself, its test message and the login code that goes through it are set up
// in the console only.
func mcpAlertTools() []mcpTool {
	return []mcpTool{
		{
			Name:   "get_alerts",
			Title:  "Get alerts",
			Method: "GET",
			Path:   "/api/v1/alerts",
			Description: "Returns the alert settings: the Telegram bot's status, the alert rules, the latest alert events and whether the login code is on. " +
				"Alerts are sent to a Telegram chat only. The bot and chat are set up in the admin console, not through MCP, and no rule is evaluated until Telegram is configured and enabled.\n" +
				"Answer: `{telegram, rules, events, login_second_factor}`.\n" +
				"`telegram`: `configured` (a bot token and chat are saved), `enabled`, `chat_id`, `token_hint` (the last four characters of the bot token; the token itself is never returned), " +
				"`verified_at` (when a test message last succeeded, or null), `source` (`database`: saved in the console; `environment`: from the Outlet's environment; `default`: none), `environment` (whether the environment names a bot).\n" +
				"`rules`: one object per rule, keyed `tunnel_down`, `service_down`, `tunnel_unstable`, `route_error`, `dns_failure`, `error_spike`, `rate_limit`, `latency`, `outlet_restart`, `disk_low`, `memory_low`, `login`; " +
				"each has `enabled` and its thresholds. update_alert_rules describes what each watches.\n" +
				"`events`: the 50 latest notifications, newest first: `{id, kind (the rule that raised it), subject (what it is about, such as a tunnel name), message, opened_at, resolved_at (null while the problem is still open), " +
				"sent (delivered to Telegram), error (delivery failure code, or null)}`.\n" +
				"Errors: 503 persistence_failed.",
		},
		{
			Name:   "update_alert_rules",
			Title:  "Update alert rules",
			Method: "PUT",
			Path:   "/api/v1/alerts/rules",
			Body:   alertRulesBody(),
			Description: "Replaces the alert rules: which problems are reported to Telegram, and their thresholds. Call get_alerts first and send its `rules` back with the change; the answer is get_alerts's. " +
				"The change is audited as `alert_rules.update`. It doesn't touch the Telegram bot, which is set up in the console.\n" +
				"Required keys: tunnel_down, route_error, dns_failure, error_spike, login and rate_limit; leaving one out is an error. " +
				"The other six (service_down, latency, outlet_restart, disk_low, memory_low, tunnel_unstable) keep their saved value when left out.\n" +
				"A rule that is present is taken whole: a field missing from it counts as 0 or false, not as the saved value, so a partial rule is rejected for a threshold out of range, " +
				"or, for a rule that is only `enabled`, silently switches it off. Always send every field of each rule you include. " +
				"Thresholds are checked even for a rule that is switched off.\n" +
				"A rule with `enabled: false` stops alerting about its problem; for the rules that track an ongoing problem, an alert still open for it closes without a notice.\n" +
				"The administrator sign-in alert (`login`) can be switched on here but not off: that stays with the console.\n" +
				"Errors: 400 invalid_request (a required key missing or null, an unknown field, a value of the wrong type); 400 invalid_alert_rules (a value outside its range; nothing is saved); 403 mcp_sign_in_alert (`login` switched off); 503 persistence_failed.",
			Idempotent: true,
		},
	}
}

// alertRulesBody is the body of PUT /api/v1/alerts/rules, as control.AlertRules.
func alertRulesBody() schema {
	enabled := sBoolean("Alert about this problem.")
	toggle := func(description string) schema {
		return sObject(description, schema{"enabled": enabled}, "enabled")
	}
	return sObject("The alert rules, as get_alerts shows them under `rules`. Each rule is an object with every field it lists.", schema{
		"tunnel_down": sObject("A tunnel that has finished registration isn't connected for longer than `after_minutes`. A recovery notice follows when it reconnects.", schema{
			"enabled":       enabled,
			"after_minutes": sInteger("Minutes the tunnel may stay disconnected before alerting (1 to 1440). Default 5.", 1, 1440),
		}, "enabled", "after_minutes"),
		"service_down": sObject("A service of a connected tunnel isn't serving for longer than `after_minutes` (the Connector can't reach the app, or the check through the tunnel fails). Keeps the saved value when left out.", schema{
			"enabled":       enabled,
			"after_minutes": sInteger("Minutes the service may stay down before alerting (1 to 1440). Default 5.", 1, 1440),
		}, "enabled", "after_minutes"),
		"tunnel_unstable": sObject("A tunnel reconnects, or its tunnel process restarts, `min_reconnects` times within an hour. At most one alert an hour per tunnel. Keeps the saved value when left out.", schema{
			"enabled":        enabled,
			"min_reconnects": sInteger("Reconnects or restarts within an hour that trigger the alert (2 to 100). Default 3.", 2, 100),
		}, "enabled", "min_reconnects"),
		"route_error": toggle("A public address fails its TLS or certificate check (made every 5 minutes; two failures in a row alert, and a certificate close to expiry counts as failing), or reports a route error."),
		"dns_failure": toggle("The DNS lookup of the public addresses fails (checked every 15 minutes)."),
		"error_spike": sObject("An hour (the current or the previous UTC hour) has at least `min_requests` requests and a 5xx rate of `threshold_percent` or more. At most once per hour window.", schema{
			"enabled":           enabled,
			"threshold_percent": sNumber("5xx rate, in percent of requests, that triggers the alert (0.1 to 100). Default 5.", 0.1, 100),
			"min_requests":      sInteger("Requests the hour needs before the rate counts (1 to 1,000,000). Default 50.", 1, 1_000_000),
		}, "enabled", "threshold_percent", "min_requests"),
		"login": toggle("Every administrator sign-in is reported, with the email, the address it came from and the browser."),
		"rate_limit": sObject("`min_blocked` or more requests were rejected by rate limits within 10 minutes. At most one alert every 30 minutes, naming the limit and the top clients and endpoints.", schema{
			"enabled":     enabled,
			"min_blocked": sInteger("Rejected requests within 10 minutes that trigger the alert (1 to 1,000,000). Default 500.", 1, 1_000_000),
		}, "enabled", "min_blocked"),
		"latency": sObject("An hour's p95 latency, of the Outlet's own time or of the services', is at least `increase_percent` above the p95 of the previous 7 days, over at least `min_requests` requests in the hour. Keeps the saved value when left out.", schema{
			"enabled":          enabled,
			"increase_percent": sNumber("Increase over the previous 7 days' p95, in percent, that triggers the alert (10 to 1000). Default 50.", 10, 1000),
			"min_requests":     sInteger("Requests the hour needs before it counts (1 to 1,000,000). Default 100.", 1, 1_000_000),
		}, "enabled", "increase_percent", "min_requests"),
		"outlet_restart": toggle("The Outlet started after the previous run didn't stop cleanly (a crash, an out-of-memory kill, a power loss). Keeps the saved value when left out."),
		"disk_low": sObject("Free space on the Outlet's data disk falls below `min_free_percent`. A recovery notice follows 2 percentage points above it. Keeps the saved value when left out.", schema{
			"enabled":          enabled,
			"min_free_percent": sInteger("Free disk space, in percent, below which to alert (1 to 50). Default 10.", 1, 50),
		}, "enabled", "min_free_percent"),
		"memory_low": sObject("Free memory (against the container's limit if there is one, else the host's) is below `min_free_percent` three checks in a row, a minute apart. A recovery notice follows 2 percentage points above it. Keeps the saved value when left out.", schema{
			"enabled":          enabled,
			"min_free_percent": sInteger("Free memory, in percent, below which to alert (1 to 50). Default 10.", 1, 50),
		}, "enabled", "min_free_percent"),
	}, "tunnel_down", "route_error", "dns_failure", "error_spike", "login", "rate_limit")
}
