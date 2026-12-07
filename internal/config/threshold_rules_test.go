package config

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func validRule() ThresholdRuleConfig {
	return ThresholdRuleConfig{
		ID:        "login-errors",
		EventType: []string{"LOGIN_ERROR"},
		Threshold: 11,
		Window:    15 * time.Minute,
	}
}

func TestThresholdRules_Defaults(t *testing.T) {
	rules := []ThresholdRuleConfig{validRule()}
	if err := NormalizeThresholdRules(rules); err != nil {
		t.Fatalf("NormalizeThresholdRules: %v", err)
	}
	r := rules[0]
	if r.Count != "events" || r.Severity != "warning" || r.MaxOpenAlerts != 10 {
		t.Errorf("defaults: count=%q severity=%q max_open_alerts=%d, want events, warning, 10", r.Count, r.Severity, r.MaxOpenAlerts)
	}
	if got := r.CheckType(); got != "threshold_rule:login-errors" {
		t.Errorf("CheckType() = %q", got)
	}
}

func TestThresholdRules_NormalizesEventTypesAndGroupBy(t *testing.T) {
	r := validRule()
	r.EventType = []string{"login_error"}
	r.GroupBy = []string{"user", "client", "user"}
	rules := []ThresholdRuleConfig{r}
	if err := NormalizeThresholdRules(rules); err != nil {
		t.Fatalf("NormalizeThresholdRules: %v", err)
	}
	if want := []string{"LOGIN_ERROR"}; !reflect.DeepEqual(rules[0].EventType, want) {
		t.Errorf("event_type = %v, want %v", rules[0].EventType, want)
	}
	if want := []string{"client", "user"}; !reflect.DeepEqual(rules[0].GroupBy, want) {
		t.Errorf("group_by = %v, want %v (sorted, no repeats)", rules[0].GroupBy, want)
	}
}

func TestThresholdRules_ScalarAndListEventType(t *testing.T) {
	cfg, err := LoadConfigQuiet(writeConfig(t, `
keycloak:
  global:
    threshold_rules:
      - id: one-type
        event_type: login_error
        client_id: security-admin-console
        threshold: 6
        window: 15m
      - id: two-types
        event_type: ["RESET_PASSWORD_ERROR", "UPDATE_PASSWORD_ERROR"]
        client_id: ["a", "b"]
        error_not: ["cookie_not_found"]
        group_by: [user]
        count: distinct_ips
        user_exists: true
        severity: critical
        max_open_alerts: 3
        tenants: ["t1"]
        realms: ["acme"]
        title: "Password errors"
        threshold: 11
        window: 1h
`))
	if err != nil {
		t.Fatalf("LoadConfigQuiet: %v", err)
	}
	rules := cfg.Keycloak.Global.ThresholdRules
	if len(rules) != 2 {
		t.Fatalf("loaded %d rules, want 2", len(rules))
	}
	if want := []string{"LOGIN_ERROR"}; !reflect.DeepEqual(rules[0].EventType, want) {
		t.Errorf("scalar event_type = %v, want %v", rules[0].EventType, want)
	}
	if want := []string{"security-admin-console"}; !reflect.DeepEqual(rules[0].ClientID, want) {
		t.Errorf("scalar client_id = %v, want %v", rules[0].ClientID, want)
	}
	if rules[0].Threshold != 6 || rules[0].Window != 15*time.Minute {
		t.Errorf("threshold/window = %d/%v", rules[0].Threshold, rules[0].Window)
	}
	want := ThresholdRuleConfig{
		ID:            "two-types",
		EventType:     []string{"RESET_PASSWORD_ERROR", "UPDATE_PASSWORD_ERROR"},
		ErrorNot:      []string{"cookie_not_found"},
		ClientID:      []string{"a", "b"},
		UserExists:    true,
		GroupBy:       []string{"user"},
		Count:         "distinct_ips",
		Threshold:     11,
		Window:        time.Hour,
		Severity:      "critical",
		MaxOpenAlerts: 3,
		Tenants:       []string{"t1"},
		Realms:        []string{"acme"},
		Title:         "Password errors",
	}
	if !reflect.DeepEqual(rules[1], want) {
		t.Errorf("second rule = %+v\nwant %+v", rules[1], want)
	}
}

func TestThresholdRules_Invalid(t *testing.T) {
	cases := []struct {
		name     string
		mutate   func(r *ThresholdRuleConfig)
		fragment string
	}{
		{"missing id", func(r *ThresholdRuleConfig) { r.ID = "" }, "id"},
		{"bad id", func(r *ThresholdRuleConfig) { r.ID = "Bad_ID" }, "id"},
		{"no event type", func(r *ThresholdRuleConfig) { r.EventType = nil }, "event_type"},
		{"zero threshold", func(r *ThresholdRuleConfig) { r.Threshold = 0 }, "threshold"},
		{"zero window", func(r *ThresholdRuleConfig) { r.Window = 0 }, "window"},
		{"unknown group_by", func(r *ThresholdRuleConfig) { r.GroupBy = []string{"host"} }, "group_by"},
		{"unknown count", func(r *ThresholdRuleConfig) { r.Count = "sum" }, "count"},
		{"error severity", func(r *ThresholdRuleConfig) { r.Severity = "error" }, "severity"},
		{"negative cap", func(r *ThresholdRuleConfig) { r.MaxOpenAlerts = -1 }, "max_open_alerts"},
		{"distinct ips grouped by ip", func(r *ThresholdRuleConfig) { r.Count = "distinct_ips"; r.GroupBy = []string{"ip"} }, "distinct_ips"},
		{"distinct users grouped by user", func(r *ThresholdRuleConfig) { r.Count = "distinct_users"; r.GroupBy = []string{"user"} }, "distinct_users"},
		{"bad event type pattern", func(r *ThresholdRuleConfig) { r.EventType = []string{"LOGIN_[ERROR"} }, "pattern"},
		{"bad error pattern", func(r *ThresholdRuleConfig) { r.Error = []string{"a?b"} }, "pattern"},
		{"empty error_not entry", func(r *ThresholdRuleConfig) { r.ErrorNot = []string{""} }, "pattern"},
		{"empty client id", func(r *ThresholdRuleConfig) { r.ClientID = []string{""} }, "client_id"},
	}
	for _, tc := range cases {
		r := validRule()
		tc.mutate(&r)
		err := NormalizeThresholdRules([]ThresholdRuleConfig{r})
		if err == nil {
			t.Errorf("%s: no error", tc.name)
			continue
		}
		if !strings.Contains(err.Error(), tc.fragment) {
			t.Errorf("%s: error %q does not mention %q", tc.name, err, tc.fragment)
		}
	}
}

func TestThresholdRules_DuplicateID(t *testing.T) {
	err := NormalizeThresholdRules([]ThresholdRuleConfig{validRule(), validRule()})
	if err == nil || !strings.Contains(err.Error(), "duplicate") || !strings.Contains(err.Error(), "login-errors") {
		t.Errorf("error = %v, want one naming the duplicate id", err)
	}
}

// The error says which rule is wrong, by id when it has one and by position
// when it does not.
func TestThresholdRules_ErrorNamesTheRule(t *testing.T) {
	bad := validRule()
	bad.Threshold = 0
	err := NormalizeThresholdRules([]ThresholdRuleConfig{validRule2("first"), bad})
	if err == nil || !strings.Contains(err.Error(), `"login-errors"`) {
		t.Errorf("error = %v, want it to name rule login-errors", err)
	}
	noID := validRule()
	noID.ID = ""
	err = NormalizeThresholdRules([]ThresholdRuleConfig{validRule2("first"), noID})
	if err == nil || !strings.Contains(err.Error(), "rule 2") {
		t.Errorf("error = %v, want it to name rule 2", err)
	}
}

func validRule2(id string) ThresholdRuleConfig {
	r := validRule()
	r.ID = id
	return r
}

func TestThresholdRules_Scope(t *testing.T) {
	r := validRule()
	if !r.AppliesToTenant("any") || !r.AppliesToRealm("any") {
		t.Error("a rule with no tenants or realms applies everywhere")
	}
	r.Tenants, r.Realms = []string{"t1"}, []string{"acme"}
	if !r.AppliesToTenant("t1") || r.AppliesToTenant("t2") {
		t.Error("tenants scope not honoured")
	}
	if !r.AppliesToRealm("acme") || r.AppliesToRealm("other") {
		t.Error("realms scope not honoured")
	}
	r.EventType = []string{"IDENTITY_PROVIDER_*_ERROR", "CLIENT_LOGIN_ERROR"}
	for typ, want := range map[string]bool{
		"IDENTITY_PROVIDER_LOGIN_ERROR": true,
		"CLIENT_LOGIN_ERROR":            true,
		"LOGIN_ERROR":                   false,
	} {
		if got := r.MatchesEventType(typ); got != want {
			t.Errorf("MatchesEventType(%s) = %v, want %v", typ, got, want)
		}
	}
}

func TestLoad_ThresholdRulesInvalidFailsTheLoad(t *testing.T) {
	_, err := LoadConfigQuiet(writeConfig(t, `
keycloak:
  global:
    threshold_rules:
      - id: no-threshold
        event_type: LOGIN_ERROR
        window: 15m
`))
	if err == nil || !strings.Contains(err.Error(), "keycloak.global.threshold_rules") {
		t.Errorf("error = %v, want one naming keycloak.global.threshold_rules", err)
	}
}
