package config

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/spf13/viper"
)

// The loader drops a key it does not know without a word. For most of the
// configuration a dropped key leaves a default in place. In a threshold rule
// or the event monitor it removes a limit: realm: [prod] for realms runs the
// rule in every realm, and event_type for event_types makes the monitor alert
// on every error, update and delete event. So these two blocks refuse a key
// they do not know.

// knownKeys returns the mapstructure keys of a configuration struct.
func knownKeys(of any) []string {
	t := reflect.TypeOf(of)
	out := make([]string, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("mapstructure"), ",")
		if name != "" && name != "-" {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// unknownKey returns the first key of block, in order, that is not among
// known, or "" when there is none. A block that is not a mapping has no keys.
func unknownKey(block any, known []string) string {
	var keys []string
	switch m := block.(type) {
	case map[string]any:
		for k := range m {
			keys = append(keys, k)
		}
	case map[any]any:
		for k := range m {
			keys = append(keys, fmt.Sprint(k))
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		if !slices.Contains(known, strings.ToLower(k)) {
			return k
		}
	}
	return ""
}

// checkEventAlertingKeys rejects an unknown key in keycloak.global's
// event_monitor block and in each of its threshold_rules.
func checkEventAlertingKeys(v *viper.Viper) error {
	monitorKeys := knownKeys(EventMonitorConfig{})
	if k := unknownKey(v.Get("keycloak.global.event_monitor"), monitorKeys); k != "" {
		return fmt.Errorf("keycloak.global.event_monitor: unknown key %q; the keys are %s", k, strings.Join(monitorKeys, ", "))
	}

	ruleKeys := knownKeys(ThresholdRuleConfig{})
	rules, _ := v.Get("keycloak.global.threshold_rules").([]any)
	for i, rule := range rules {
		k := unknownKey(rule, ruleKeys)
		if k == "" {
			continue
		}
		name := fmt.Sprintf("rule %d", i+1)
		if m, ok := rule.(map[string]any); ok {
			if id, ok := m["id"].(string); ok && id != "" {
				name = fmt.Sprintf("rule %q", id)
			}
		}
		return fmt.Errorf("keycloak.global.threshold_rules: %s: unknown key %q; the keys are %s", name, k, strings.Join(ruleKeys, ", "))
	}
	return nil
}
