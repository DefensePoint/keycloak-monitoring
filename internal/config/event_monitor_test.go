package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func boolPtr(b bool) *bool { return &b }

// With no event_monitor block the monitor alerts as it always has: on, and
// with no list of its own.
func TestEventMonitor_AbsentBlockIsEnabledWithNoList(t *testing.T) {
	var c EventMonitorConfig
	if !c.IsEnabled() {
		t.Error("zero value: IsEnabled() = false, want true")
	}
	if c.Listed("LOGIN_ERROR") {
		t.Error("zero value: Listed(LOGIN_ERROR) = true, want false")
	}
}

func TestEventMonitor_ExplicitFalseDisables(t *testing.T) {
	c := EventMonitorConfig{Enabled: boolPtr(false)}
	if c.IsEnabled() {
		t.Error("enabled: false: IsEnabled() = true")
	}
}

func TestEventMonitor_ListMatchesExactAndWildcard(t *testing.T) {
	c := EventMonitorConfig{EventTypes: []string{"DELETE_ACCOUNT", "*_DELETE"}}
	for _, typ := range []string{"DELETE_ACCOUNT", "CLIENT_DELETE"} {
		if !c.Listed(typ) {
			t.Errorf("Listed(%s) = false, want true", typ)
		}
	}
	for _, typ := range []string{"LOGIN_ERROR", "DELETE_ACCOUNT_ERROR"} {
		if c.Listed(typ) {
			t.Errorf("Listed(%s) = true, want false", typ)
		}
	}
}

// Keycloak event types are upper case; a list written in lower case means
// the same types.
func TestEventMonitor_NormalizeUppercases(t *testing.T) {
	c := EventMonitorConfig{EventTypes: []string{"delete_account"}}
	if err := c.Normalize(); err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if !c.Listed("DELETE_ACCOUNT") {
		t.Error("Listed(DELETE_ACCOUNT) = false after normalizing delete_account")
	}
}

// A pattern that could never match as written must stop the start, not pass
// for a list that silently alerts on nothing.
func TestEventMonitor_NormalizeRejectsBadPattern(t *testing.T) {
	for _, entry := range []string{"LOGIN_[ERROR", "", "A?B"} {
		c := EventMonitorConfig{EventTypes: []string{entry}}
		err := c.Normalize()
		if err == nil {
			t.Errorf("Normalize(%q) = nil, want an error", entry)
			continue
		}
		if !strings.Contains(err.Error(), `"`+entry+`"`) {
			t.Errorf("Normalize(%q) error %q does not name the entry", entry, err)
		}
	}
}

func TestMatchPattern(t *testing.T) {
	cases := []struct {
		pattern, value string
		want           bool
	}{
		{"*", "ANYTHING", true},
		{"*", "", true},
		{"LOGIN_ERROR", "LOGIN_ERROR", true},
		{"LOGIN_ERROR", "LOGIN_ERRORS", false},
		{"LOGIN", "LOGIN_ERROR", false},
		{"IDENTITY_PROVIDER_*_ERROR", "IDENTITY_PROVIDER_LOGIN_ERROR", true},
		{"IDENTITY_PROVIDER_*_ERROR", "IDENTITY_PROVIDER_POST_LOGIN_ERROR", true},
		{"IDENTITY_PROVIDER_*_ERROR", "IDENTITY_PROVIDER_LOGIN", false},
		{"IDENTITY_PROVIDER_*_ERROR", "IDENTITY_PROVIDER_ERROR", false},
		{"*_ERROR", "LOGIN_ERROR", true},
		{"*_ERROR", "LOGIN_ERROR_X", false},
		{"LOGIN*", "LOGIN", true},
		{"A*B*C", "AxxBxxC", true},
		{"A*B*C", "AxxCxxB", false},
		{"A*A", "A", false},
	}
	for _, c := range cases {
		if got := MatchPattern(c.pattern, c.value); got != c.want {
			t.Errorf("MatchPattern(%q, %q) = %v, want %v", c.pattern, c.value, got, c.want)
		}
	}
}

func TestLoad_EventMonitorFromYAML(t *testing.T) {
	cfg, err := LoadConfigQuiet(writeConfig(t, `
keycloak:
  global:
    event_monitor:
      enabled: false
      event_types: ["delete_account"]
`))
	if err != nil {
		t.Fatalf("LoadConfigQuiet: %v", err)
	}
	em := cfg.Keycloak.Global.EventMonitor
	if em.Enabled == nil || *em.Enabled {
		t.Errorf("enabled = %v, want false", em.Enabled)
	}
	if want := []string{"DELETE_ACCOUNT"}; !reflect.DeepEqual(em.EventTypes, want) {
		t.Errorf("event_types = %v, want %v", em.EventTypes, want)
	}

	cfg, err = LoadConfigQuiet(writeConfig(t, `
keycloak:
  global:
    realms: ["acme"]
`))
	if err != nil {
		t.Fatalf("LoadConfigQuiet: %v", err)
	}
	if got := cfg.Keycloak.Global.EventMonitor.Enabled; got != nil {
		t.Errorf("omitted block: enabled = %v, want nil", *got)
	}
}

func TestLoad_EventMonitorBadPatternFailsTheLoad(t *testing.T) {
	_, err := LoadConfigQuiet(writeConfig(t, `
keycloak:
  global:
    event_monitor:
      event_types: ["LOGIN_[ERROR"]
`))
	if err == nil {
		t.Fatal("LoadConfigQuiet = nil error, want a failure")
	}
	if !strings.Contains(err.Error(), "keycloak.global.event_monitor") {
		t.Errorf("error %q does not name keycloak.global.event_monitor", err)
	}
}

// An install that copies the example starts quiet: only a few rare event
// types alert one by one.
func TestExampleConfig_EventMonitorIsQuiet(t *testing.T) {
	example, err := os.ReadFile(filepath.Join("..", "..", "config.yaml.example"))
	if err != nil {
		t.Fatalf("read config.yaml.example: %v", err)
	}
	t.Setenv("KC_STAGING_CLIENT_SECRET", "x")
	t.Setenv("PROD_KEYCLOAK_CLIENT_SECRET", "x")
	cfg, err := LoadConfigQuiet(writeConfig(t, string(example)))
	if err != nil {
		t.Fatalf("config.yaml.example: %v", err)
	}
	em := cfg.Keycloak.Global.EventMonitor
	if !em.IsEnabled() {
		t.Error("the example turns the event monitor off; it should stay on for the listed types")
	}
	want := []string{"DELETE_ACCOUNT", "REMOVE_TOTP", "REMOVE_CREDENTIAL"}
	if !reflect.DeepEqual(em.EventTypes, want) {
		t.Errorf("event_types = %v, want %v", em.EventTypes, want)
	}
}
