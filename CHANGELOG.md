# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [2.4.1] - 2026-12-22

### Fixed

- An SSO login's risk level shows with its user on the Events page. Keycloak saves the `IDENTITY_PROVIDER_POST_LOGIN` event, which carries the risk level of a login AMFA scored in the provider's post login flow, without a user, so the User column was empty and the event was missing from a search by user. KMT now takes the user from the event's `amfa_user_id` detail, which the Adaptive MFA plugin sets to the user it scored, when Keycloak sent none. The row shows the user id, because Keycloak sends no username with this event. Events stored before the upgrade keep an empty user unless the poller reads them again. The stored Keycloak events, and the alerts and threshold rules that count them, are unchanged.

## [2.4.0] - 2026-12-09

### Added

- `keycloak.global.event_monitor` switches the per-event alerts off or limits them to a list of event types. The event monitor raises one alert per event type, realm and client for every Keycloak event whose type contains `ERROR`, `UPDATE` or `DELETE`, with no threshold, and until now there was no way to turn that off: a busy realm with many clients got an alert and a notification for each, including ordinary user actions such as `UPDATE_PASSWORD`. `enabled: false` stops them all; `event_types` names the only event types that alert, as exact names or patterns with `*`, such as `["DELETE_ACCOUNT", "*_DELETE"]`. With the block left out nothing changes. `config.yaml.example` now ships the block with `DELETE_ACCOUNT`, `REMOVE_TOTP` and `REMOVE_CREDENTIAL`, so an install that copies it starts quiet; an existing `config.yaml` is not affected. Alerts already open stay open when the list is narrowed. See [Event Monitor](docs/configuration.md#event-monitor).

- `keycloak.global.threshold_rules` adds configurable threshold checks on Keycloak events. The built-in event checks count one event type per realm with a fixed shape; a rule selects events by type (with `*` wildcards), by error (`error`, `error_not`), by client and by whether the user exists, counts them per realm or per client, user or source address (`group_by`), counts events or distinct addresses or users (`count`), and alerts when the count reaches `threshold` within `window`. That covers checks such as "more than 10 failed logins with a wrong password in 15 minutes", "one account tried from 4 addresses in an hour" and "a client's secret rejected 3 times in 15 minutes". Rule alerts resolve, re-notify and honour silences like the built-in checks'. Each rule keeps at most `max_open_alerts` alerts open per tenant, 10 by default; further groups over the threshold share one summary alert per realm, so a password spray across many accounts does not open an alert for each. Startup warns when a rule counts what an enabled built-in check or the event monitor also alerts on, and resolves the open alerts of rules that were removed or re-scoped. A key a rule or the `event_monitor` block does not have, such as `realm` for `realms`, stops startup, since dropping it would run the rule wider than written. Rule alerts in a realm that is deleted or no longer monitored resolve and free their place under `max_open_alerts`. A rule's `tenants` entry that names no enabled tenant, and a `realms` entry the tenant does not have, are logged as warnings, so a misspelled scope does not leave a rule silently not running. The rules run in the event checker and need `event_checker.enabled: true`. See [Threshold Rules](docs/configuration.md#threshold-rules).

### Changed

- A realm's first event collection no longer raises event monitor alerts for the events that came before it. A realm with no events stored reads back over the lookback window on its first collection, and each event type and client in that history used to open an alert, so a new tenant, or a realm added to an existing one, posted a day of old events at once. Those events are still stored and shown on the Events page. A realm that already has events stored, as after a restart or an outage, alerts on everything it collects, as before.

- Stored Keycloak events get an index on tenant, realm name, event type and time, which the event checks and threshold rules use to count a realm's events inside a time window. It is built once at the first start after the upgrade; on a TimescaleDB table of 3.5 million events that took about 3 seconds and added 183 MB. One poll of a rule across 20 realms of that table then took 10 to 40 ms for windows up to an hour, down from 40 to 85 ms.

## [2.3.0] - 2026-12-07

### Added

- An event's details show why AMFA gave the login its risk level, and the MCP `get_event` tool returns it. Before, KMT had only the level, so answering "why was this login Risk 3" meant turning on debug logging in the AMFA engine and finding the login there. The dialog's **AMFA Details** now has **Why this risk level**: the engine's own ordered steps for that decision, such as which signals differed from the user's norm and what raised or lowered the level, with the scoring mode. The same data is `risk_explanation` (`mode` and `reasons`) on the tenant events API (`/api/tenants/{tenantID}/events` and `/api/tenants/{tenantID}/events/{eventID}`) and on `get_event`; `list_events` does not return it. KMT shows what the engine recorded and does not work the reasons out itself, so it needs an AMFA engine that stores them (1.4.0 or later) read over its monitoring API (`amfa.api.base_url`). A login scored before that engine upgrade, or read over the database transport, keeps its level and the dialog says the reasons were not recorded. When the engine answers the Keycloak plugin too late and the realm's fallback level is applied, the engine still stores its own decision for the login: its reasons then explain a different level, so the dialog shows them apart, under **AMFA's decision (not applied)** with the engine's level, and `risk_explanation` carries that level as `risk_level`, with `applied: false` on `get_event`. The `events` table gets a nullable `risk_explanation` column on startup. See [Why a login got its risk level](docs/amfa-integration.md#why-a-login-got-its-risk-level).

### Changed

- The AMFA mirror polls every 20 seconds by default instead of 30. A login's AMFA details (location, VPN flag, device, and now the reasons for its risk level) reach its event on the mirror's next poll, so they trail the login's row by up to 20 seconds instead of 30. A deployment that sets `keycloak.global.amfa_mirror.poll_interval` keeps its value; one that leaves it out moves to 20 seconds on upgrade, which is one and a half times the AMFA requests per realm and merge passes over the events table. Set `poll_interval: 30s` to keep the earlier behaviour.

- The bundled demo's AMFA tenant runs the AMFA engine 1.4.0 instead of 1.3.0, so its new logins show why they got their risk level. The plugin, the admin UI and the test realm are unchanged. The seeded logins were scored before and show no reasons.

## [2.2.0] - 2026-12-03

### Added

- **Test connection** checks the monitoring client's roles, and the tenant form has a **Test connection** button. Before, the test only checked that a token was issued, so a client without `view-realm` or `view-events` passed and the tenant then showed nothing. It now checks `view-realm`, `view-users`, `view-clients`, `view-events` and `view-identity-providers` in each realm Keycloak lists for the client, by making the calls the monitors make (and, where those calls cannot tell, such as `query-users` on Keycloak 25 and earlier, from the roles in the client's token), and answers `warning` with the missing roles per realm, or that the client cannot list any realm, or that the Admin API rejected its token, as Red Hat build of Keycloak 26.6.9 and later do for a client without the `kc-admin-api` client scope. The reply of `POST /api/tenants/test-connection` gains an `access` field with the realms and their missing roles, and its `status` can now be `warning` besides `success` and `error`. The setup docs add `view-identity-providers` to the scoped roles, since the identity provider checks need it.
- `make docker-demo-up AMFA=1` adds an AMFA tenant to the bundled demo: a Keycloak 26.6 with the Adaptive MFA plugin and admin UI 1.1.0, the AMFA engine 1.2.0 with its own PostgreSQL and Redis, and a Mailpit for the email step-up codes. Its `test-amfa` realm is the engine's 1.2.0 test realm with a login user, `alice`. KMT reads it over the engine's monitoring API, with the AMFA mirror, the AMFA alert checks and the AMFA fallback check on, and the first start seeds 15 users and about 730 AMFA logins over 30 days, so the AMFA KPI cards and map have data. The browser, the plugin and the engine all reach that Keycloak at `http://localhost:18082`, so no hosts file entry or certificate is needed. Without `AMFA=1` the demo is unchanged, and the tenant shows as disabled. `amfa-demo/seed.sh` takes `SKIP_RO_ROLE=1` for a KMT that reads AMFA over the API.
- The bundled demo has data from the start. Each Keycloak's `demo` realm is imported from `deployments/local/demo-realm.json`, with three users (`demo-alice`, `demo-bob`, `demo-carol`, passwords in `docs/setup.md`) and a `demo-app` client for password logins; a `demo` realm kept from an earlier demo gets the users and client it lacks. Every start logs the demo users in once and adds a wrong-password and an unknown-user login, so the Events page and the metrics show activity; a demo user whose password was changed in Keycloak is skipped with a warning. The configuration and event checks are on in the demo's `config.bundled.yaml`, polled every minute, so the Alerts page lists what they find in the demo Keycloaks.
- `make docker-demo-up` starts the bundled demo from a clean checkout with no preparation. On its first run it creates `.env` from `.env.example` and fills the dashboard password and the five `BUNDLED_*` secrets with random values, then prints the dashboard login. Only values that are empty or missing are filled: a value already set is never changed, so the passwords stored in a retained demo keep matching. If it generates the database or Keycloak admin password while volumes from an earlier demo exist, it says to remove them with `make docker-demo-clean`.
- A tenant can carry the Keycloak version an operator enters, as `keycloak_version` in `config.yaml` or the "Keycloak version" field of the tenant form. Keycloak 26.7 and later, and Red Hat build of Keycloak 26.6.9, report their version only to a client that can administer the master realm, so with the recommended read-only roles the check for a newer Keycloak release was skipped. It now uses the entered version while Keycloak reports none. The dashboard and the Health page show that version, marked as entered in the tenant settings, and the Health page shows the day it was set; a version Keycloak reports always takes its place. The value must read as a Keycloak version, such as `26.7.5`, or the tenant is not saved; for a `config.yaml` tenant the server logs the refusal at startup and the tenant keeps its earlier settings.
- An event check, `amfa_fallback` under `keycloak.global.event_checker.checks`, alerts when logins did not get the AMFA engine's decision. When the Adaptive MFA plugin cannot reach the engine, or it errors or times out, a login continues at the realm's fallback risk level, or is refused in mandatory failure mode, and nothing said so: with the fallback level at 1, an engine outage let every login through without a step-up. The check counts the logins whose Keycloak events carry the plugin's `decision_source` detail `fallback` or `engine_unreachable_denied`, once per login, and raises one alert per realm (severity error, default threshold 1 within 5m) that resolves once logins get the engine's decision again. It reads Keycloak's events, not AMFA, so it works while the engine is down. Like the other event checks it runs only with `event_checker.enabled: true`; it is off unless `amfa_fallback.enabled` is set.

### Changed

- The bundled demo's AMFA tenant runs the Adaptive MFA plugin 1.1.1, its admin UI 1.2.0 and the AMFA engine 1.3.0, instead of 1.1.0, 1.1.0 and 1.2.0. The engine image is now published for linux/arm64 too, so on Apple silicon Docker runs it natively instead of emulating amd64.

### Fixed

- The Events page, the Dashboard and a user's events page now show events that arrive while the page is open. A range such as "Last 7 days" was turned into a fixed start and end when it was picked, and the auto-refresh and the Events page's Refresh button kept asking for that window, so newer events, and their types in the Event type suggestions, appeared only after the range was picked again; the Refresh button looked as if it had worked. Such a range now ends at the moment of each request. A custom start and end stays fixed. The Events page no longer writes a relative range into the address as `start` and `end`, which turned it into a custom range on reload; a custom range is still written there.
- A tenant created in the interface or through the API while KMT was starting is now monitored. The monitor pool listed the tenants, started their monitors, and only then followed tenant changes, so a tenant created in between got no monitor and no Keycloak client until the next restart: no events or metrics were collected, and every configuration check for it failed with `keycloak client not available for this tenant`. Likewise a tenant disabled or deleted then stayed monitored, and an updated one kept its old settings. Startup takes as long as starting the existing tenants' monitors, which is longer while a tenant's Keycloak does not answer. The pool now follows changes before it lists the tenants, and a tenant changed, disabled or removed during startup ends up as its last change left it. A tenant both listed and announced gets one monitor, and the notice of a tenant whose monitor already runs no longer raises a DOWN alert or schedules a retry.
- `docs/keycloak-setup.md` named only the master `admin` role as bringing back the Keycloak version, memory and uptime, and only from Keycloak 26.7. `manage-realm` from `master-realm` brings them back too, and both can change the master realm, so neither is read-only; Red Hat build of Keycloak 26.6.9 hides them as well. The pages' note now says these details need a master realm administrator.
- A tenant whose monitoring client lacks `view-realm` in a realm it has never read, such as a client created in one realm with only some of its roles, now lists that realm and collects its events. Before, the realm was never stored, so the tenant showed no realms and no events while its health stayed UP, whether it was created in the interface or in `config.yaml`; the only sign was the log line `Monitoring client cannot view this realm's settings`. The realm is stored with its name only and shown as "Can't read", with no settings and no settings warning, until the client can read it; the first full read replaces it, and a realm deleted in Keycloak is retired as before. The API leaves out `last_checked` for such a realm.

## [2.1.0] - 2026-11-19

### Added

- The AMFA geolocation map and event details place a failed login that AMFA stored without a risk decision, such as a wrong password or an unknown user, by the location AMFA recorded for its address. This needs an AMFA engine that stores coordinates for every login (engine migration `5ae8978564f9`); with an older engine these failures stay off the map, and KMT works as before.
- A configuration check warns before the client secret of an identity provider expires. Keycloak does not know the date, so it is listed per provider under `keycloak.global.config_checker.checks.identity_provider_secret_expiry.secrets`, as the provider shows it. A warning comes 30 days before, an error 7 days before, which email also gets with the default thresholds, and a critical alert from that day on. A listed provider or realm Keycloak does not have raises a warning, and an entry naming no enabled tenant is logged.
- The product name is configurable. A new `branding` section, also settable as `MONITORING_BRANDING_*`, sets `name` (default "Keycloak Monitoring Tool"), `short_name` (default `KMT`) and `logo_text` (default `Keycloak`), which name the product in the web UI, notifications, PDF reports and the MCP server, and `vendor` and `contact_email`, which PDF reports credit as author and contact. The Slack username and the new `{{product}}` placeholder in the email subject follow `branding.name` unless set, and the MCP server name and report file names are made from the names with accents stripped. With a custom `name` but the default `vendor`, the server logs a warning at startup, since reports would still credit the default vendor. With no branding configured, every text stays as it was. The logo images are not part of the branding.
- `keycloak.global.amfa_authenticator_ids`, or a comma-separated `MONITORING_KEYCLOAK_GLOBAL_AMFA_AUTHENTICATOR_IDS`, lists further provider IDs that mark a realm as using AMFA, for an extension that registers the AMFA authenticators under its own IDs. Before, such realms got no AMFA sections and no error. The Adaptive MFA plugin's `adaptive-auth` and `conditional-adaptive-auth` are always matched, and the list is empty by default. Any listed ID marks a realm as using AMFA, so list only AMFA authenticators; the IDs in effect are logged at startup as "AMFA authenticator IDs".
- `deployments/postgres/users-index-preflight.sql` checks an existing database before the server takes it over: it reports, without printing any values, which unique indexes on `users` are missing, whether each would fail to build, and the ids of the accounts that share a value. `deployments/postgres/README.md` says how to resolve such duplicate accounts while the server cannot start.
- Documentation: a guide to enabling the MCP server and connecting AI clients to it (`docs/mcp-operations.md`), moving an existing database to a new deployment (`docs/deployment.md`), and an AMFA integration guide that covers both ways of reading AMFA and a local walkthrough.

### Changed

- Builds with Go 1.27.3 and Node.js 26.12.1, and Go modules and npm packages are updated within their ranges.

### Fixed

- AMFA events show the IP address, country and VPN flag of a failed login that AMFA stored without a risk decision, such as a wrong password or an unknown user, and a failed login from a VPN address counts as a flagged IP. In API mode this needs an AMFA engine that includes the same fix. These failures have no coordinates, so they are still not on the geolocation map.
- A tenant created or edited in the interface gets AMFA alerts and mirrored AMFA events when its AMFA toggle is on, and loses them when AMFA is turned off or the tenant is disabled or deleted, without a restart. Before, the AMFA checker and mirror only ran for `config.yaml` tenants. A save that leaves the tenant's AMFA connection as it was keeps them running. When AMFA is turned off, or the tenant is disabled or deleted, the tenant's open AMFA alerts are resolved with a notice saying AMFA is no longer checked for it, and startup does the same for every tenant without a checker. If the tenants cannot be loaded at startup for AMFA, startup now fails instead of logging a warning and running without AMFA alerts and mirroring.
- The configuration and event checks start and stop with tenant changes: a tenant created or enabled in the interface is checked without a restart, and one disabled or deleted stops being checked at once. Disabling a tenant also resolves its open configuration and event alerts, with a resolution notice saying it is no longer monitored; nothing would ever have resolved them. A tenant already disabled when the server starts, such as one disabled before the upgrade, gets the same at startup. Deleting a tenant removes its alerts, as before.
- Upgrade note: with `event_checker.enabled: true`, the event checks now cover every enabled tenant, including tenants created in the interface, which before had them only if they were in `config.yaml`. Those tenants can raise event alerts from the first run after the upgrade. There is no per-tenant switch: to keep one tenant quiet, add an alert silence with its `tenant_id`, narrowed with `alert_type` (such as `LOGIN_ERROR`) if needed.
- The configuration checks read every identity provider of a realm; Keycloak lists only the first 100 unless asked for more, so SAML certificate and metadata checks skipped the rest
- A refused login shows as one event, with its AMFA data, instead of twice: once from Keycloak (`LOGIN_ERROR`, or `IDENTITY_PROVIDER_POST_LOGIN_ERROR` for an SSO login) and once from AMFA (`LOGIN_ERROR`). AMFA stores a failed login under the id of its Keycloak event rather than the decision id, so the two were never merged. A wrong code entered before the right one is merged the same way, and keeps its own AMFA data next to the login's.
- The event type filter on the events page suggests every event type in the selected time range and realm. Before, it suggested only the types on the current page, and once a type was chosen, only that type. `GET /api/tenants/{tenantID}/stats` now also returns `by_type`, the event count per type.
- A login's AMFA data goes onto the Keycloak event of its own type. Before, it was copied onto every Keycloak event with the same `amfa_event_id`, so a wrong code entered before the right one showed the AMFA data and successful status of the login, and an SSO login's `IDENTITY_PROVIDER_POST_LOGIN` events got it too. When no event of its own type arrives within five minutes, the data is merged onto the others as before, so an SSO login whose `LOGIN` carries no `amfa_event_id` shows as two rows for up to five minutes.
- `keycloak.global.version_checker.enabled: true` had no effect: the checker was never built, so the Health page never showed an update notice. It now works and stays off by default. Page loads share one request to GitHub, a failed request is remembered for a minute (or `cache_ttl` if shorter) and logged once as a warning, and the dashboard and Health page no longer wait for GitHub: they show the last known release and fetch a newer one in the background. Only a plain release number such as 26.4.2 is compared; a vendor or distribution build, such as Red Hat build of Keycloak, is not shown as behind, the Health page says "Update check does not apply to this build", and the version result carries `version_comparable: false`.
- On Keycloak 26.7 and later, which leave the version, memory and uptime out of server info unless the monitoring account holds the master admin role, the dashboard, Health page and realm page show "Not available" for each missing detail instead of 0 B, zero uptime and a NaN% memory bar. While the server is up, they say that these details require the master admin role.
- A long server version, such as a vendor build's, stays inside the Keycloak Server Status card on the Health page instead of running past its edge.
- The Settings page shows "Unknown" for a missing commit or build date instead of "unknown" and "Invalid Date". Released images now report their build date, and the `make docker-build*`, `make docker-up` and `make docker-demo-up` builds pass the version, commit and build date into the images.
- The server starts when a unique index on `users` is missing, such as after a process stopped while the index was being rewritten. Before, the migration built the index over the whole column and failed on every start once two accounts were blank in it. The missing index is now created as intended before migrating, and if live accounts share a value, the error names the index and `deployments/postgres/users-index-preflight.sql`. The rewrite of these indexes runs in one transaction, so a failure keeps the old index.
- The bundled demo's Keycloak setup adds the `kc-admin-api` client scope to `monitoring-service` when the Keycloak build has it (Red Hat build of Keycloak 26.6.9 and later), whose Admin API refuses tokens without it with 401, so the setup failed at server info. A Keycloak upgrade does not add the scope to an existing client; `docs/keycloak-setup.md` and `docs/troubleshooting.md` say how to add it.

## [2.0.2] - 2026-10-20

### Fixed

- The AMFA geolocation map on the events page shows again; every production build showed "AMFA Geo Map unavailable" with "Minified React error #130"

## [2.0.1] - 2026-10-20

Everyone signs in once more after upgrading: sessions from 2.0.0 carry no account ID and are refused.

### Fixed

- Deactivating, blocking or reactivating a user, or changing their password, ends their existing web sessions at once, on every server instance; before, a session stayed valid until it expired
- The session of an inactive or blocked account, or of a username no account holds any more, is refused
- Renaming a simple-auth user no longer fails with "Failed to check username availability"
- A session from before a rename can no longer act as a new account that took the old username

## [2.0.0] - 2026-10-19

### Changed

- Builds with Go 1.27.2 and Node.js 26; base images are pinned by digest and run on Debian 13
- The server refuses to start with an empty, unexpanded or published session secret, and `config.yaml` has no built-in database password
- `${NAME}` placeholders in `config.yaml` are expanded from the environment
- Logout is a POST request, and the session cookie is never sent over plain HTTP
- The event alert checker and the configuration checks are off until enabled in `config.yaml`
- The server Compose template publishes the API and web on loopback only, and so does the local stack for the MCP server

### Added

- PKCE and a nonce on the SSO login, bound to the browser; see the PKCE note in `docs/keycloak-setup.md` before requiring it in Keycloak
- A bundled two-Keycloak demo: `make docker-demo-up`
- Events API filters by type, severity, minimum risk and user, and a lookup of one event by id
- Reading AMFA over its read-only monitoring API instead of its database
- Deactivating and reactivating custom roles from the Roles page
- An MCP limit that stops an SSO user's tokens after a period without SSO sign-in
- Alerts when a tenant's monitor cannot start or its polled events cannot be stored
- Indexes and pre-creation scripts for the alert listings (`deployments/postgres`)
- Upgrade path for databases from early single-tenant releases

### Fixed

- Admin is granted by email only when the identity provider verified the address
- A duplicate verified email can no longer take over an SSO account
- Cross-origin credentialed and state-changing requests are refused
- Cloud metadata endpoints are refused outside link-local, and the SAML metadata fetch is guarded and size-capped
- Deleted and inactive roles no longer grant access, and role permissions are saved on create
- Event polling on Keycloak before 26.2 reads every event of a burst
- Events are polled from where the last poll stopped, and events without a Keycloak id get a stable id
- Configuration, health and threshold alerts resolve when fixed and reopen when they recur
- Alert silences apply to the event, AMFA and configuration checkers
- Notifications are sent once per occurrence, with timeouts and retries, and GitLab issues close only when their last alert resolves
- A re-saved Keycloak event keeps the risk level merged from AMFA
- Client secrets are no longer returned from the clients route
- Many smaller fixes to tenants, RBAC, reports and the MCP server

## [1.0.1] - 2026-09-22

### Added

- Multi-tenant Keycloak monitoring from a single platform
- Real-time event tracking for logins, logouts, registrations, and security events
- Automated security configuration scanning for realms, clients, and identity providers
- Alert management with severity-based filtering and lifecycle tracking
- Notification integrations for Slack, email, and GitLab
- Dashboard analytics with interactive charts
- Role-based access control (RBAC) with Admin, Operator, and Viewer roles
- Dual authentication support (simple and OAuth2/OIDC)
- TimescaleDB integration for time-series event storage
- RESTful API with Swagger documentation
- MCP server for exposing monitoring data to MCP clients
- Docker Compose deployment with multi-stage builds
- SECURITY.md, CODE_OF_CONDUCT.md, and CONTRIBUTING.md

[2.4.1]: https://github.com/DefensePoint/keycloak-monitoring/releases/tag/v2.4.1
[2.4.0]: https://github.com/DefensePoint/keycloak-monitoring/releases/tag/v2.4.0
[2.3.0]: https://github.com/DefensePoint/keycloak-monitoring/releases/tag/v2.3.0
[2.2.0]: https://github.com/DefensePoint/keycloak-monitoring/releases/tag/v2.2.0
[2.1.0]: https://github.com/DefensePoint/keycloak-monitoring/releases/tag/v2.1.0
[2.0.2]: https://github.com/DefensePoint/keycloak-monitoring/releases/tag/v2.0.2
[2.0.1]: https://github.com/DefensePoint/keycloak-monitoring/releases/tag/v2.0.1
[2.0.0]: https://github.com/DefensePoint/keycloak-monitoring/releases/tag/v2.0.0
[1.0.1]: https://github.com/DefensePoint/keycloak-monitoring/releases/tag/v1.0.1
