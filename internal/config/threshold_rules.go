package config

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ThresholdRuleCheckPrefix starts the check type of every threshold rule's
// alerts; the rule's id follows it.
const ThresholdRuleCheckPrefix = "threshold_rule:"

// Values of ThresholdRuleConfig.Count.
const (
	ThresholdCountEvents        = "events"
	ThresholdCountDistinctIPs   = "distinct_ips"
	ThresholdCountDistinctUsers = "distinct_users"
)

// Values of ThresholdRuleConfig.GroupBy.
const (
	ThresholdGroupClient = "client"
	ThresholdGroupUser   = "user"
	ThresholdGroupIP     = "ip"
)

// ThresholdRuleConfig is one entry of keycloak.global.threshold_rules: alert
// when the Keycloak events it selects reach a count within a time window. The
// rules run in the event checker, so they need event_checker.enabled.
type ThresholdRuleConfig struct {
	// ID names the rule in its alerts and in silences. Lower-case letters,
	// digits and hyphens.
	ID string `mapstructure:"id"`
	// EventType selects events by type: exact names or patterns with *.
	EventType []string `mapstructure:"event_type"`
	// Error, when set, keeps only events with one of these errors; ErrorNot
	// drops events with one of these. Exact values or patterns with *.
	Error    []string `mapstructure:"error"`
	ErrorNot []string `mapstructure:"error_not"`
	// ClientID, when set, keeps only events of these clients. Exact.
	ClientID []string `mapstructure:"client_id"`
	// UserExists keeps only events Keycloak tied to a known user.
	UserExists bool `mapstructure:"user_exists"`
	// GroupBy counts separately, within a realm, for each client, user (the
	// username attempted) or ip. Empty counts the realm as a whole.
	GroupBy []string `mapstructure:"group_by"`
	// Count is what is counted: events, distinct_ips or distinct_users.
	Count string `mapstructure:"count"`
	// Threshold is the count at which the rule alerts (count >= threshold).
	Threshold int `mapstructure:"threshold"`
	// Window is how far back the count reaches.
	Window time.Duration `mapstructure:"window"`
	// Severity of the alerts: info, warning or critical.
	Severity string `mapstructure:"severity"`
	// MaxOpenAlerts caps the rule's open alerts per tenant; groups beyond it
	// are reported in one summary alert per realm.
	MaxOpenAlerts int `mapstructure:"max_open_alerts"`
	// Tenants and Realms limit where the rule runs. Empty means everywhere.
	Tenants []string `mapstructure:"tenants"`
	Realms  []string `mapstructure:"realms"`
	// Title replaces the alert title built from the rule.
	Title string `mapstructure:"title"`
}

// CheckType is the check type of the rule's alerts.
func (r ThresholdRuleConfig) CheckType() string { return ThresholdRuleCheckPrefix + r.ID }

// AppliesToTenant reports whether the rule runs for the tenant.
func (r ThresholdRuleConfig) AppliesToTenant(tenantID string) bool {
	return len(r.Tenants) == 0 || slices.Contains(r.Tenants, tenantID)
}

// AppliesToRealm reports whether the rule runs for the realm.
func (r ThresholdRuleConfig) AppliesToRealm(realmName string) bool {
	return len(r.Realms) == 0 || slices.Contains(r.Realms, realmName)
}

// MatchesEventType reports whether the rule selects events of eventType.
func (r ThresholdRuleConfig) MatchesEventType(eventType string) bool {
	for _, pattern := range r.EventType {
		if MatchPattern(pattern, eventType) {
			return true
		}
	}
	return false
}

var thresholdRuleID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// NormalizeThresholdRules fills each rule's defaults (count events, severity
// warning, max_open_alerts 10), upper-cases its event types, sorts group_by,
// and validates it. An error names the rule by id, or by position when it has
// no usable id.
func NormalizeThresholdRules(rules []ThresholdRuleConfig) error {
	seen := make(map[string]bool, len(rules))
	for i := range rules {
		r := &rules[i]
		if !thresholdRuleID.MatchString(r.ID) {
			return fmt.Errorf("rule %d: id %q must be 1 to 63 lower-case letters, digits or hyphens, starting with a letter or digit", i+1, r.ID)
		}
		if seen[r.ID] {
			return fmt.Errorf("rule %d: duplicate id %q", i+1, r.ID)
		}
		seen[r.ID] = true
		if err := r.normalize(); err != nil {
			return fmt.Errorf("rule %q: %w", r.ID, err)
		}
	}
	return nil
}

func (r *ThresholdRuleConfig) normalize() error {
	if len(r.EventType) == 0 {
		return fmt.Errorf("event_type is required")
	}
	for i, entry := range r.EventType {
		if err := ValidatePattern(entry); err != nil {
			return fmt.Errorf("event_type: %w", err)
		}
		r.EventType[i] = strings.ToUpper(entry)
	}
	// In a fixed order, so the same configuration gives the same error.
	for _, field := range []struct {
		name string
		list []string
	}{{"error", r.Error}, {"error_not", r.ErrorNot}} {
		for _, entry := range field.list {
			if err := ValidatePattern(entry); err != nil {
				return fmt.Errorf("%s: %w", field.name, err)
			}
		}
	}
	for _, entry := range r.ClientID {
		if entry == "" {
			return fmt.Errorf("client_id has an empty entry")
		}
	}

	for _, g := range r.GroupBy {
		switch g {
		case ThresholdGroupClient, ThresholdGroupUser, ThresholdGroupIP:
		default:
			return fmt.Errorf("group_by %q is not one of client, user, ip", g)
		}
	}
	slices.Sort(r.GroupBy)
	r.GroupBy = slices.Compact(r.GroupBy)

	if r.Count == "" {
		r.Count = ThresholdCountEvents
	}
	switch r.Count {
	case ThresholdCountEvents:
	case ThresholdCountDistinctIPs:
		if slices.Contains(r.GroupBy, ThresholdGroupIP) {
			return fmt.Errorf("count distinct_ips cannot be grouped by ip: every group would count 1")
		}
	case ThresholdCountDistinctUsers:
		if slices.Contains(r.GroupBy, ThresholdGroupUser) {
			return fmt.Errorf("count distinct_users cannot be grouped by user: every group would count 1")
		}
	default:
		return fmt.Errorf("count %q is not one of events, distinct_ips, distinct_users", r.Count)
	}

	if r.Threshold < 1 {
		return fmt.Errorf("threshold must be 1 or more, got %d", r.Threshold)
	}
	if r.Window <= 0 {
		return fmt.Errorf("window must be a positive duration such as 15m, got %s", r.Window)
	}

	if r.Severity == "" {
		r.Severity = "warning"
	}
	switch r.Severity {
	case "info", "warning", "critical":
	default:
		return fmt.Errorf("severity %q is not one of info, warning, critical", r.Severity)
	}

	if r.MaxOpenAlerts == 0 {
		r.MaxOpenAlerts = 10
	}
	if r.MaxOpenAlerts < 1 {
		return fmt.Errorf("max_open_alerts must be 1 or more, got %d", r.MaxOpenAlerts)
	}
	return nil
}
