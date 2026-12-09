package config

import (
	"strings"
	"testing"
)

// A misspelled key in a rule used to be dropped without a word, and the rule
// ran wider than written: realm: [prod] ran in every realm.
func TestLoad_ThresholdRuleUnknownKeyFailsTheLoad(t *testing.T) {
	cases := map[string]string{
		"realm":    "        realm: [prod]\n",
		"group-by": "        group-by: [ip]\n",
		"errors":   "        errors: [\"invalid_user_credentials\"]\n",
	}
	for key, line := range cases {
		_, err := LoadConfigQuiet(writeConfig(t, `
keycloak:
  global:
    threshold_rules:
      - id: fine
        event_type: LOGIN_ERROR
        threshold: 5
        window: 15m
      - id: misspelled
        event_type: LOGIN_ERROR
        threshold: 5
        window: 15m
`+line))
		if err == nil {
			t.Errorf("key %q: the config loaded", key)
			continue
		}
		for _, want := range []string{"keycloak.global.threshold_rules", `"misspelled"`, `"` + key + `"`} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("key %q: error %q does not name %s", key, err, want)
			}
		}
	}
}

func TestLoad_ThresholdRuleEveryKnownKeyLoads(t *testing.T) {
	cfg, err := LoadConfigQuiet(writeConfig(t, `
keycloak:
  global:
    threshold_rules:
      - id: full
        title: "Everything set"
        event_type: LOGIN_ERROR
        error: ["a"]
        error_not: ["b"]
        client_id: ["app"]
        user_exists: true
        group_by: [ip]
        count: distinct_users
        threshold: 5
        window: 15m
        severity: critical
        max_open_alerts: 3
        tenants: [t1]
        realms: [r1]
`))
	if err != nil {
		t.Fatalf("a rule using every documented key did not load: %v", err)
	}
	if len(cfg.Keycloak.Global.ThresholdRules) != 1 {
		t.Fatalf("rules = %d, want 1", len(cfg.Keycloak.Global.ThresholdRules))
	}
}

// event_type for event_types leaves the list empty, and the monitor alerts on
// every error, update and delete event again.
func TestLoad_EventMonitorUnknownKeyFailsTheLoad(t *testing.T) {
	_, err := LoadConfigQuiet(writeConfig(t, `
keycloak:
  global:
    event_monitor:
      enabled: true
      event_type: ["DELETE_ACCOUNT"]
`))
	if err == nil || !strings.Contains(err.Error(), "keycloak.global.event_monitor") || !strings.Contains(err.Error(), `"event_type"`) {
		t.Errorf("error = %v, want one naming keycloak.global.event_monitor and \"event_type\"", err)
	}
}
