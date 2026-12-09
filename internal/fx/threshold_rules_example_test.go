package fx

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/DefensePoint/keycloak-monitoring/internal/config"
)

// uncommentThresholdRules returns the example config with its commented-out
// threshold_rules block made live: the "# threshold_rules:" line and the
// "#   ..." lines that follow it, each with its "# " removed.
func uncommentThresholdRules(t *testing.T, example string) string {
	t.Helper()
	const start, body = "    # threshold_rules:", "    #   "
	lines := strings.Split(example, "\n")
	found := false
	for i := 0; i < len(lines); i++ {
		if lines[i] != start {
			continue
		}
		found = true
		lines[i] = "    threshold_rules:"
		for j := i + 1; j < len(lines) && strings.HasPrefix(lines[j], body); j++ {
			lines[j] = "    " + strings.TrimPrefix(lines[j], "    # ")
		}
		break
	}
	if !found {
		t.Fatalf("config.yaml.example has no %q line", start)
	}
	return strings.Join(lines, "\n")
}

// The rules the example shows must load as written, and must not alert twice
// beside the example's own event_monitor block.
func TestExampleConfig_ThresholdRulesAreValid(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "config.yaml.example"))
	if err != nil {
		t.Fatalf("read config.yaml.example: %v", err)
	}
	t.Setenv("KC_STAGING_CLIENT_SECRET", "x")
	t.Setenv("PROD_KEYCLOAK_CLIENT_SECRET", "x")
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(uncommentThresholdRules(t, string(raw))), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := config.LoadConfigQuiet(path)
	if err != nil {
		t.Fatalf("the example's threshold_rules do not load: %v", err)
	}

	var ids []string
	for _, r := range cfg.Keycloak.Global.ThresholdRules {
		ids = append(ids, r.ID)
	}
	want := []string{"login-bad-credentials", "login-one-account-many-ips", "client-secret-rejected", "idp-errors"}
	if !slices.Equal(ids, want) {
		t.Fatalf("example rules = %v, want %v", ids, want)
	}

	// As shipped, the event checker is off, which is the one thing to hear.
	if got := thresholdRuleWarnings(cfg.Keycloak.Global); len(got) != 1 || !strings.Contains(got[0], "event_checker") {
		t.Errorf("warnings with the checker off = %q, want only the one about event_checker", got)
	}

	// Turned on, with the built-in checks the rules replace turned off as the
	// example's comment says, nothing alerts twice.
	global := cfg.Keycloak.Global
	global.EventChecker.Enabled = true
	global.EventChecker.Checks.LoginError.Enabled = false
	global.EventChecker.Checks.ClientError.Enabled = false
	global.EventChecker.Checks.IdpError.Enabled = false
	if got := thresholdRuleWarnings(global); len(got) != 0 {
		t.Errorf("warnings with the rules in place of their built-in checks = %q, want none", got)
	}
}
