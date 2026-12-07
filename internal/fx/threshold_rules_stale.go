package fx

import (
	"context"
	"strings"
	"time"

	"github.com/DefensePoint/keycloak-monitoring/internal/config"
	"github.com/DefensePoint/keycloak-monitoring/internal/domain"
	"github.com/DefensePoint/keycloak-monitoring/internal/logger"
)

// staleRuleAlertsTimeout bounds the sweep, which runs while the server starts.
const staleRuleAlertsTimeout = 30 * time.Second

// staleRuleAlertStore is the alert repository as the stale-alert sweep needs
// it. alerts.Repository has it.
type staleRuleAlertStore interface {
	ListOpenByCheckPrefix(ctx context.Context, prefix string) ([]*domain.Alert, error)
	Resolve(ctx context.Context, tenantID, alertID string) error
}

// resolveStaleThresholdRuleAlerts resolves the open alerts of threshold rules
// that no longer cover them, and returns how many it resolved.
//
// A rule's alerts resolve when a run of the rule finds their condition gone.
// Nothing runs for a rule taken out of the configuration, for a tenant or
// realm a rule's scope no longer includes, or for any rule once the event
// checker is turned off, so those alerts would stay open for good. They are
// resolved without a notification: the condition was not seen to clear, the
// configuration changed.
func resolveStaleThresholdRuleAlerts(ctx context.Context, store staleRuleAlertStore, global config.KeycloakInstanceConfig, log *logger.Logger) int {
	open, err := store.ListOpenByCheckPrefix(ctx, config.ThresholdRuleCheckPrefix)
	if err != nil {
		logWarn(log, "Could not list open threshold rule alerts to resolve those no rule covers any more", logger.Err(err))
		return 0
	}

	rules := make(map[string]config.ThresholdRuleConfig, len(global.ThresholdRules))
	if global.EventChecker.Enabled {
		for _, rule := range global.ThresholdRules {
			rules[rule.ID] = rule
		}
	}

	resolved := 0
	for _, alert := range open {
		ruleID := strings.TrimPrefix(alert.CheckType, config.ThresholdRuleCheckPrefix)
		if rule, ok := rules[ruleID]; ok && rule.AppliesToTenant(alert.TenantID) && rule.AppliesToRealm(alert.RealmName) {
			continue
		}
		if err := store.Resolve(ctx, alert.TenantID, alert.AlertID); err != nil {
			logWarn(log, "Could not resolve a threshold rule alert no rule covers any more",
				logger.Str("tenant_id", alert.TenantID), logger.Str("alert_id", alert.AlertID), logger.Err(err))
			continue
		}
		resolved++
	}
	if resolved > 0 {
		logInfo(log, "Resolved threshold rule alerts no rule covers any more", logger.Int("alerts", resolved))
	}
	return resolved
}
