package fx

import (
	"slices"
	"testing"

	"github.com/DefensePoint/keycloak-monitoring/internal/config"
)

func TestEventMonitorAlertsOnRule_Wildcards(t *testing.T) {
	list := func(types ...string) config.EventMonitorConfig {
		m := config.EventMonitorConfig{EventTypes: types}
		if err := m.Normalize(); err != nil {
			t.Fatal(err)
		}
		return m
	}
	cases := []struct {
		name    string
		monitor config.EventMonitorConfig
		rule    string
		want    bool
	}{
		{"no list, wildcard rule that takes error types", config.EventMonitorConfig{}, "LOGIN_*", true},
		{"no list, rule on an error type", config.EventMonitorConfig{}, "LOGIN_ERROR", true},
		{"no list, rule on a plain type", config.EventMonitorConfig{}, "LOGIN", false},
		{"pattern against pattern", list("LOGIN_*"), "*_ERROR", true},
		{"patterns that share nothing", list("LOGOUT*"), "LOGIN*", false},
		{"listed name the rule's pattern takes", list("LOGIN_ERROR"), "LOGIN_*", true},
	}
	for _, c := range cases {
		r := normalizedRules(t, rule("r", c.rule))[0]
		if got := eventMonitorAlertsOnRule(c.monitor, r); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestUnmatchedRuleTenants(t *testing.T) {
	rules := normalizedRules(t,
		rule("everywhere", "LOGIN_ERROR"),
		rule("typo", "LOGIN_ERROR", func(r *config.ThresholdRuleConfig) { r.Tenants = []string{"prod", "Stage"} }),
	)
	u := &unmatchedRuleTenants{rules: rules}

	got := u.newlyUnmatched(map[string]bool{"prod": true, "stage": true})
	want := []ruleTenant{{rule: "typo", tenant: "Stage"}}
	if !slices.Equal(got, want) {
		t.Fatalf("first report = %v, want %v", got, want)
	}
	if again := u.newlyUnmatched(map[string]bool{"prod": true, "stage": true}); len(again) != 0 {
		t.Errorf("second report = %v, want nothing: one warning per entry", again)
	}
	// The tenant appears, then goes: that is news again.
	if got := u.newlyUnmatched(map[string]bool{"prod": true, "Stage": true}); len(got) != 0 {
		t.Errorf("report with the tenant running = %v, want nothing", got)
	}
	if got := u.newlyUnmatched(map[string]bool{"prod": true}); !slices.Equal(got, want) {
		t.Errorf("report after the tenant went = %v, want %v", got, want)
	}
}

// The workers report tenant changes to the warning only when some rule names
// tenants; with none, there is nothing to check.
func TestNewEventsCheckWorkers_WatchesRuleTenants(t *testing.T) {
	scoped := normalizedRules(t, rule("scoped", "LOGIN_ERROR", func(r *config.ThresholdRuleConfig) { r.Tenants = []string{"prod"} }))
	w := newEventsCheckWorkers(config.EventCheckerConfig{}, scoped, ecEventReaderStub{}, ecRealmRepoStub{}, ecFakeAlertStore{}, ecFakeNotifier{}, nil, nil)
	if w.tenantsChanged == nil {
		t.Error("tenantsChanged is not set for a rule with a tenants list")
	}
	open := normalizedRules(t, rule("open", "LOGIN_ERROR"))
	w = newEventsCheckWorkers(config.EventCheckerConfig{}, open, ecEventReaderStub{}, ecRealmRepoStub{}, ecFakeAlertStore{}, ecFakeNotifier{}, nil, nil)
	if w.tenantsChanged != nil {
		t.Error("tenantsChanged is set though no rule names tenants")
	}
}
