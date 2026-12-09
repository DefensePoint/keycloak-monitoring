package fx

import (
	"fmt"
	"maps"
	"sync"
	"time"

	"github.com/DefensePoint/keycloak-monitoring/internal/config"
	"github.com/DefensePoint/keycloak-monitoring/internal/eventscheck"
	"github.com/DefensePoint/keycloak-monitoring/internal/logger"
)

// storedEventRetention is how long Keycloak events are kept: the retention
// policy pkg/database puts on the events hypertable.
const storedEventRetention = 90 * 24 * time.Hour

// buildThresholdRuleChecks returns a check for each configured rule that
// applies to the tenant.
func buildThresholdRuleChecks(
	tenantID string,
	realmsFn eventscheck.RealmsFunc,
	events eventscheck.EventGroupCounter,
	rules []config.ThresholdRuleConfig,
	open eventscheck.OpenAlertLister,
	silencer eventscheck.Silencer,
	log eventscheck.Logger,
	resolveAfter time.Duration,
) []eventscheck.Check {
	var out []eventscheck.Check
	for _, rule := range rules {
		if !rule.AppliesToTenant(tenantID) {
			continue
		}
		out = append(out, eventscheck.NewThresholdRuleCheck(rule, events, open, silencer, log, tenantID, realmsFn, resolveAfter))
	}
	return out
}

// thresholdRuleCheckTypes returns the check type of every rule, whichever
// tenants it applies to.
func thresholdRuleCheckTypes(rules []config.ThresholdRuleConfig) []string {
	out := make([]string, 0, len(rules))
	for _, rule := range rules {
		out = append(out, rule.CheckType())
	}
	return out
}

// builtInEventCheck is an enabled built-in event check and the event types
// it counts.
type builtInEventCheck struct {
	key        string
	eventTypes []string
}

// enabledBuiltInEventChecks lists the built-in checks that count events by
// type, with the types they count once their defaults are applied. The AMFA
// fallback check is not among them: it counts logins by how AMFA decided
// them, which no rule on an event type reports.
func enabledBuiltInEventChecks(c config.EventCheckerChecks) []builtInEventCheck {
	orDefault := func(configured []string, defaults ...string) []string {
		if len(configured) > 0 {
			return configured
		}
		return defaults
	}
	var out []builtInEventCheck
	if c.LoginError.Enabled {
		out = append(out, builtInEventCheck{"login_error", []string{"LOGIN_ERROR"}})
	}
	if c.ClientError.Enabled {
		out = append(out, builtInEventCheck{"client_error", []string{"CLIENT_LOGIN_ERROR"}})
	}
	if c.CodeToToken.Enabled {
		out = append(out, builtInEventCheck{"code_to_token", []string{"CODE_TO_TOKEN_ERROR"}})
	}
	if c.IdpError.Enabled {
		out = append(out, builtInEventCheck{"idp_error", orDefault(c.IdpError.EventTypes,
			"IDENTITY_PROVIDER_LOGIN_ERROR", "IDENTITY_PROVIDER_POST_LOGIN_ERROR",
			"IDENTITY_PROVIDER_RESPONSE_ERROR", "IDENTITY_PROVIDER_RETRIEVE_TOKEN_ERROR")})
	}
	if c.CommonErrors.Enabled {
		out = append(out, builtInEventCheck{"common_errors", orDefault(c.CommonErrors.EventTypes,
			"REGISTER_ERROR", "RESET_PASSWORD_ERROR", "LOGOUT_ERROR")})
	}
	return out
}

// eventMonitorAlertsOnRule reports whether the per-event monitor, as
// configured, also raises alerts for events the rule counts. The rule's event
// types and the monitor's list may both hold patterns, so the question is
// whether some event type fits one of each.
func eventMonitorAlertsOnRule(monitor config.EventMonitorConfig, rule config.ThresholdRuleConfig) bool {
	if !monitor.IsEnabled() {
		return false
	}
	alertsOn := monitor.EventTypes
	if len(alertsOn) == 0 {
		// No list: the monitor alerts on types containing one of these words.
		alertsOn = []string{"*ERROR*", "*UPDATE*", "*DELETE*"}
	}
	for _, counted := range rule.EventType {
		for _, alerted := range alertsOn {
			if config.PatternsOverlap(counted, alerted) {
				return true
			}
		}
	}
	return false
}

// ruleTenant is one entry of a rule's tenants list.
type ruleTenant struct {
	rule   string
	tenant string
}

// unmatchedRuleTenants warns about entries of a rule's tenants list that name
// no tenant the event checker runs for: a typo, a different spelling, or a
// disabled or deleted tenant. The rule does not run there, and nothing else
// says so. It warns once per entry, once the tenants have settled, and again
// if the entry matches a tenant for a while and then stops matching.
type unmatchedRuleTenants struct {
	rules []config.ThresholdRuleConfig
	log   *logger.Logger
	// settle is how long the tenants must have stayed unchanged before the
	// entries are judged; zero means ruleTenantsSettle. warn replaces the
	// log line, for tests.
	settle time.Duration
	warn   func(ruleTenant)

	mu     sync.Mutex
	warned map[ruleTenant]bool
	// latest is the tenants as last reported, and timer the pending check.
	latest map[string]bool
	timer  *time.Timer
}

// newlyUnmatched returns the entries that match none of the running tenants
// and have not been reported since they last matched one.
func (u *unmatchedRuleTenants) newlyUnmatched(running map[string]bool) []ruleTenant {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.warned == nil {
		u.warned = map[ruleTenant]bool{}
	}
	var out []ruleTenant
	for _, rule := range u.rules {
		for _, tenantID := range rule.Tenants {
			entry := ruleTenant{rule: rule.ID, tenant: tenantID}
			if running[tenantID] {
				delete(u.warned, entry)
				continue
			}
			if !u.warned[entry] {
				u.warned[entry] = true
				out = append(out, entry)
			}
		}
	}
	return out
}

// ruleTenantsSettle is how long the running tenants must have stayed
// unchanged before a rule's tenants entries are judged against them.
const ruleTenantsSettle = 30 * time.Second

// report takes the tenants the checker now runs for and, once they have
// stayed unchanged for the settle time, warns about the unmatched entries.
// On a first start the checker starts with no tenant and each one is
// announced as it is created from config.yaml, so judging at once would
// report every tenant that had not arrived yet.
func (u *unmatchedRuleTenants) report(running map[string]bool) {
	settle := u.settle
	if settle <= 0 {
		settle = ruleTenantsSettle
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.latest = maps.Clone(running)
	if u.timer != nil {
		u.timer.Stop()
	}
	u.timer = time.AfterFunc(settle, u.judge)
}

// judge warns about the entries the settled tenants leave unmatched.
func (u *unmatchedRuleTenants) judge() {
	u.mu.Lock()
	latest := u.latest
	u.mu.Unlock()
	for _, entry := range u.newlyUnmatched(latest) {
		u.warnAbout(entry)
	}
}

func (u *unmatchedRuleTenants) warnAbout(entry ruleTenant) {
	if u.warn != nil {
		u.warn(entry)
		return
	}
	logWarn(u.log, "threshold rule names a tenant the event checker does not run for, so the rule does not run there; tenant IDs are matched exactly",
		logger.Str("rule", entry.rule), logger.Str("tenant", entry.tenant))
}

// thresholdRuleWarnings returns what an operator should hear at startup about
// the configured threshold rules: rules that cannot run, rules that alert on
// what something else already alerts on, and windows that cannot work.
func thresholdRuleWarnings(global config.KeycloakInstanceConfig) []string {
	rules := global.ThresholdRules
	if len(rules) == 0 {
		return nil
	}
	checker := global.EventChecker
	if !checker.Enabled {
		return []string{fmt.Sprintf("keycloak.global.threshold_rules has %d rule(s) but event_checker.enabled is false: the rules run in the event checker, so none of them runs", len(rules))}
	}
	checker.ApplyDefaults()
	builtIn := enabledBuiltInEventChecks(checker.Checks)

	var out []string
	for _, rule := range rules {
		for _, check := range builtIn {
			for _, eventType := range check.eventTypes {
				if rule.MatchesEventType(eventType) {
					out = append(out, fmt.Sprintf("threshold rule %q and the built-in check event_checker.checks.%s both count %s events, so both alert on them; turn the built-in check off if the rule replaces it",
						rule.ID, check.key, eventType))
					break
				}
			}
		}
		if eventMonitorAlertsOnRule(global.EventMonitor, rule) {
			out = append(out, fmt.Sprintf("threshold rule %q counts events the per-event monitor also alerts on one by one; narrow or turn off keycloak.global.event_monitor so they do not alert twice",
				rule.ID))
		}
		if rule.Window < checker.PollInterval {
			out = append(out, fmt.Sprintf("threshold rule %q has a window of %s, shorter than event_checker.poll_interval (%s): events between two polls can go uncounted",
				rule.ID, rule.Window, checker.PollInterval))
		}
		if rule.Window > storedEventRetention {
			out = append(out, fmt.Sprintf("threshold rule %q has a window of %s, longer than the retention of stored events (%s): it only ever counts the retained part",
				rule.ID, rule.Window, storedEventRetention))
		}
	}
	return out
}
