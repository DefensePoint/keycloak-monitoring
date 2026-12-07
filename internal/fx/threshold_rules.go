package fx

import (
	"fmt"
	"strings"
	"time"

	"github.com/DefensePoint/keycloak-monitoring/internal/config"
	"github.com/DefensePoint/keycloak-monitoring/internal/eventscheck"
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
// configured, also raises alerts for events the rule counts.
func eventMonitorAlertsOnRule(monitor config.EventMonitorConfig, rule config.ThresholdRuleConfig) bool {
	if !monitor.IsEnabled() {
		return false
	}
	if len(monitor.EventTypes) > 0 {
		for _, listed := range monitor.EventTypes {
			// Either may be a pattern; a listed name the rule selects, or a
			// rule name the list selects, is an event both alert on.
			if rule.MatchesEventType(listed) {
				return true
			}
		}
		for _, eventType := range rule.EventType {
			if monitor.Listed(eventType) {
				return true
			}
		}
		return false
	}
	// No list: the monitor alerts on types containing ERROR, UPDATE or DELETE.
	for _, eventType := range rule.EventType {
		for _, word := range []string{"ERROR", "UPDATE", "DELETE"} {
			if strings.Contains(eventType, word) {
				return true
			}
		}
	}
	return false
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
