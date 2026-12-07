package fx

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DefensePoint/keycloak-monitoring/internal/config"
	"github.com/DefensePoint/keycloak-monitoring/internal/eventscheck"
	"github.com/DefensePoint/keycloak-monitoring/internal/keycloak"
)

func (ecEventReaderStub) CountEventGroups(context.Context, keycloak.EventGroupQuery) ([]keycloak.EventGroup, error) {
	return nil, nil
}

func (tenantEventReader) CountEventGroups(context.Context, keycloak.EventGroupQuery) ([]keycloak.EventGroup, error) {
	return nil, nil
}

func normalizedRules(t *testing.T, rules ...config.ThresholdRuleConfig) []config.ThresholdRuleConfig {
	t.Helper()
	if err := config.NormalizeThresholdRules(rules); err != nil {
		t.Fatalf("NormalizeThresholdRules: %v", err)
	}
	return rules
}

func rule(id, eventType string, mutate ...func(*config.ThresholdRuleConfig)) config.ThresholdRuleConfig {
	r := config.ThresholdRuleConfig{ID: id, EventType: []string{eventType}, Threshold: 5, Window: 15 * time.Minute}
	for _, m := range mutate {
		m(&r)
	}
	return r
}

func TestBuildThresholdRuleChecks_AddsRulesForTenantInScope(t *testing.T) {
	rules := normalizedRules(t,
		rule("everywhere", "LOGIN_ERROR"),
		rule("only-t1", "LOGIN_ERROR", func(r *config.ThresholdRuleConfig) { r.Tenants = []string{"t1"} }),
	)
	realmsFn := eventscheck.RealmsFunc(func(context.Context) ([]string, error) { return []string{"master"}, nil })
	types := func(tenantID string) []string {
		return checkTypes(buildThresholdRuleChecks(tenantID, realmsFn, ecEventReaderStub{}, rules, ecFakeAlertStore{}, nil, noopEventscheckLogger{}, 0))
	}
	if got := types("t1"); !slices.Equal(got, []string{"threshold_rule:everywhere", "threshold_rule:only-t1"}) {
		t.Errorf("t1 runs %v, want both rules", got)
	}
	if got := types("t2"); !slices.Equal(got, []string{"threshold_rule:everywhere"}) {
		t.Errorf("t2 runs %v, want only the unscoped rule", got)
	}
}

// A disabled tenant's alerts are resolved by check type, so the worker must
// know the type of every rule, including one scoped to a single tenant.
func TestAlertTypes_IncludeEveryRule(t *testing.T) {
	rules := normalizedRules(t,
		rule("everywhere", "LOGIN_ERROR"),
		rule("only-t1", "LOGIN_ERROR", func(r *config.ThresholdRuleConfig) { r.Tenants = []string{"t1"} }),
	)
	checkerCfg := config.EventCheckerConfig{Enabled: true}
	checkerCfg.Checks.LoginError.Enabled = true
	w := newEventsCheckWorkers(checkerCfg, rules, ecEventReaderStub{}, ecRealmRepoStub{}, ecFakeAlertStore{}, ecFakeNotifier{}, nil, nil)
	for _, want := range []string{"login_error_events", "threshold_rule:everywhere", "threshold_rule:only-t1"} {
		if !slices.Contains(w.alertTypes, want) {
			t.Errorf("alertTypes = %v, missing %s", w.alertTypes, want)
		}
	}
}

// A tenant gets a service when only rules are configured, with every built-in
// check off.
func TestEventsWorkers_RulesAloneBuildAService(t *testing.T) {
	rules := normalizedRules(t, rule("everywhere", "LOGIN_ERROR"))
	w := newEventsCheckWorkers(config.EventCheckerConfig{Enabled: true}, rules, ecEventReaderStub{}, ecRealmRepoStub{}, ecFakeAlertStore{}, ecFakeNotifier{}, nil, nil)
	if _, ok := w.build("t1"); !ok {
		t.Error("no service built for a tenant with a rule and no built-in check")
	}
	scoped := normalizedRules(t, rule("only-t1", "LOGIN_ERROR", func(r *config.ThresholdRuleConfig) { r.Tenants = []string{"t1"} }))
	w = newEventsCheckWorkers(config.EventCheckerConfig{Enabled: true}, scoped, ecEventReaderStub{}, ecRealmRepoStub{}, ecFakeAlertStore{}, ecFakeNotifier{}, nil, nil)
	if _, ok := w.build("t2"); ok {
		t.Error("a service was built for a tenant no rule or check applies to")
	}
}

func TestThresholdRuleWarnings(t *testing.T) {
	off := false
	quietMonitor := config.EventMonitorConfig{Enabled: &off}
	base := func(rules ...config.ThresholdRuleConfig) config.KeycloakInstanceConfig {
		g := config.KeycloakInstanceConfig{EventMonitor: quietMonitor, ThresholdRules: normalizedRules(t, rules...)}
		g.EventChecker.Enabled = true
		return g
	}
	cases := []struct {
		name     string
		global   func() config.KeycloakInstanceConfig
		fragment string // "" = no warnings at all
	}{
		{"clean", func() config.KeycloakInstanceConfig { return base(rule("r", "LOGIN_ERROR")) }, ""},
		{"no rules", func() config.KeycloakInstanceConfig { return base() }, ""},
		{"checker off", func() config.KeycloakInstanceConfig {
			g := base(rule("r", "LOGIN_ERROR"))
			g.EventChecker.Enabled = false
			return g
		}, "event_checker"},
		{"login_error", func() config.KeycloakInstanceConfig {
			g := base(rule("r", "LOGIN_ERROR"))
			g.EventChecker.Checks.LoginError.Enabled = true
			return g
		}, "login_error"},
		{"client_error", func() config.KeycloakInstanceConfig {
			g := base(rule("r", "CLIENT_LOGIN_ERROR"))
			g.EventChecker.Checks.ClientError.Enabled = true
			return g
		}, "client_error"},
		{"code_to_token", func() config.KeycloakInstanceConfig {
			g := base(rule("r", "CODE_TO_*"))
			g.EventChecker.Checks.CodeToToken.Enabled = true
			return g
		}, "code_to_token"},
		{"idp_error default types", func() config.KeycloakInstanceConfig {
			g := base(rule("r", "IDENTITY_PROVIDER_*_ERROR"))
			g.EventChecker.Checks.IdpError.Enabled = true
			return g
		}, "idp_error"},
		{"common_errors configured types", func() config.KeycloakInstanceConfig {
			g := base(rule("r", "UPDATE_PASSWORD_ERROR"))
			g.EventChecker.Checks.CommonErrors.Enabled = true
			g.EventChecker.Checks.CommonErrors.EventTypes = []string{"UPDATE_PASSWORD_ERROR"}
			return g
		}, "common_errors"},
		{"common_errors default types", func() config.KeycloakInstanceConfig {
			g := base(rule("r", "RESET_PASSWORD_ERROR"))
			g.EventChecker.Checks.CommonErrors.Enabled = true
			return g
		}, "common_errors"},
		{"built-in check on another type", func() config.KeycloakInstanceConfig {
			g := base(rule("r", "REFRESH_TOKEN_ERROR"))
			g.EventChecker.Checks.LoginError.Enabled = true
			g.EventChecker.Checks.CommonErrors.Enabled = true
			return g
		}, ""},
		{"event monitor with no block", func() config.KeycloakInstanceConfig {
			g := base(rule("r", "LOGIN_ERROR"))
			g.EventMonitor = config.EventMonitorConfig{}
			return g
		}, "event_monitor"},
		{"event monitor lists the type", func() config.KeycloakInstanceConfig {
			g := base(rule("r", "IDENTITY_PROVIDER_*_ERROR"))
			g.EventMonitor = config.EventMonitorConfig{EventTypes: []string{"IDENTITY_PROVIDER_LOGIN_ERROR"}}
			return g
		}, "event_monitor"},
		{"event monitor lists other types", func() config.KeycloakInstanceConfig {
			g := base(rule("r", "LOGIN_ERROR"))
			g.EventMonitor = config.EventMonitorConfig{EventTypes: []string{"DELETE_ACCOUNT"}}
			return g
		}, ""},
		{"event monitor, no block, rule on a type it ignores", func() config.KeycloakInstanceConfig {
			g := base(rule("r", "LOGIN"))
			g.EventMonitor = config.EventMonitorConfig{}
			return g
		}, ""},
		{"window shorter than the poll", func() config.KeycloakInstanceConfig {
			g := base(rule("r", "LOGIN_ERROR", func(r *config.ThresholdRuleConfig) { r.Window = time.Minute }))
			return g
		}, "poll_interval"},
		{"window as long as the poll", func() config.KeycloakInstanceConfig {
			g := base(rule("r", "LOGIN_ERROR", func(r *config.ThresholdRuleConfig) { r.Window = 5 * time.Minute }))
			return g
		}, ""},
		{"window past the retention", func() config.KeycloakInstanceConfig {
			g := base(rule("r", "LOGIN_ERROR", func(r *config.ThresholdRuleConfig) { r.Window = 100 * 24 * time.Hour }))
			return g
		}, "retention"},
	}
	for _, tc := range cases {
		got := thresholdRuleWarnings(tc.global())
		if tc.fragment == "" {
			if len(got) != 0 {
				t.Errorf("%s: warnings %q, want none", tc.name, got)
			}
			continue
		}
		if len(got) != 1 || !strings.Contains(got[0], tc.fragment) {
			t.Errorf("%s: warnings %q, want one mentioning %q", tc.name, got, tc.fragment)
		}
		if len(got) == 1 && tc.name != "checker off" && !strings.Contains(got[0], `"r"`) {
			t.Errorf("%s: warning %q does not name the rule", tc.name, got[0])
		}
	}
}
