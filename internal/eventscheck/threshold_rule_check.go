package eventscheck

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	alertspkg "github.com/DefensePoint/keycloak-monitoring/internal/alerts"
	"github.com/DefensePoint/keycloak-monitoring/internal/alerts/clearing"
	"github.com/DefensePoint/keycloak-monitoring/internal/config"
	"github.com/DefensePoint/keycloak-monitoring/internal/domain"
	"github.com/DefensePoint/keycloak-monitoring/internal/keycloak"
)

// EventGroupCounter counts stored Keycloak events per group.
type EventGroupCounter interface {
	CountEventGroups(ctx context.Context, q keycloak.EventGroupQuery) ([]keycloak.EventGroup, error)
}

// OpenAlertLister reads a rule's stored alerts: the ones still open, which
// hold the rule's slots, and any one alert by ID, to learn whether a group
// that is over the threshold again was ignored or resolved by hand.
type OpenAlertLister interface {
	ListOpenAlertsByCheck(ctx context.Context, tenantID, checkType string) ([]*domain.Alert, error)
	GetAlertByID(ctx context.Context, tenantID, alertID string) (*domain.Alert, error)
}

const (
	// thresholdRuleGroupLimit bounds the groups one realm's count returns. A
	// realm with more groups over the threshold is reported as "or more".
	thresholdRuleGroupLimit = 1000
	// thresholdRuleResourceType is the resource type of every rule alert.
	thresholdRuleResourceType = "threshold_rule"
	// thresholdRuleOverflowKey stands for the group in a summary alert's ID.
	// No client, user or address can equal it: Postgres text cannot hold a
	// NUL. It is only ever hashed, never stored.
	thresholdRuleOverflowKey = "\x00overflow"
	// thresholdRuleOverflowResource is the resource ID a summary alert shows.
	thresholdRuleOverflowResource = "(more groups)"
	// thresholdRuleOverflowTop is how many left-over groups a summary names.
	thresholdRuleOverflowTop = 5
)

// ThresholdRuleCheck runs one configured threshold rule for one tenant: it
// alerts for each group of the selected events, per realm, whose count has
// reached the rule's threshold within its window.
//
// A rule grouped by client, user or address can have any number of groups
// over its threshold at once, as in a password spray. The rule's open alerts
// are capped at max_open_alerts for the tenant; the groups beyond the cap are
// reported together, in one summary alert per realm.
type ThresholdRuleCheck struct {
	rule     config.ThresholdRuleConfig
	counter  EventGroupCounter
	open     OpenAlertLister
	silencer Silencer
	logger   Logger
	tenantID string
	realmsFn RealmsFunc
	// resolveAfter is the checker's resolve_after: how long a resolved
	// alert's condition must have gone undetected for its return to count as
	// a new occurrence.
	resolveAfter time.Duration

	// warnedRealms holds the entries of the rule's realms list already
	// reported as realms the tenant does not have.
	warnedMu     sync.Mutex
	warnedRealms map[string]bool
}

// NewThresholdRuleCheck creates the check for rule, which must have been
// through config.NormalizeThresholdRules. silencer may be nil. resolveAfter
// is the checker service's; zero or less means clearing.DefaultResolveAfter.
func NewThresholdRuleCheck(
	rule config.ThresholdRuleConfig,
	counter EventGroupCounter,
	open OpenAlertLister,
	silencer Silencer,
	log Logger,
	tenantID string,
	realmsFn RealmsFunc,
	resolveAfter time.Duration,
) *ThresholdRuleCheck {
	if resolveAfter <= 0 {
		resolveAfter = clearing.DefaultResolveAfter
	}
	return &ThresholdRuleCheck{
		resolveAfter: resolveAfter,
		rule:         rule,
		counter:      counter,
		open:         open,
		silencer:     silencer,
		logger:       log.WithComponent("threshold_rule_check"),
		tenantID:     tenantID,
		realmsFn:     realmsFn,
	}
}

// GetCheckType returns the rule's own check type, so its alerts are listed,
// capped and resolved apart from every other rule's.
func (c *ThresholdRuleCheck) GetCheckType() string { return c.rule.CheckType() }

// GetDescription returns a human-readable description of this check.
func (c *ThresholdRuleCheck) GetDescription() string {
	return fmt.Sprintf("Threshold rule %s: %s reaching %d within %s",
		c.rule.ID, strings.Join(c.rule.EventType, ", "), c.rule.Threshold, c.rule.Window)
}

// Execute runs the rule and returns its alerts.
func (c *ThresholdRuleCheck) Execute(ctx context.Context) ([]*domain.Alert, error) {
	ev, err := c.Evaluate(ctx)
	return ev.Alerts, err
}

// ruleCandidate is a group over the threshold that no silence covers.
type ruleCandidate struct {
	alert *domain.Alert
	group keycloak.EventGroup
}

// Evaluate runs the rule and reports, besides the alerts, every realm whose
// groups it counted, so the alert of a group that dropped below the threshold
// can resolve. A realm whose count failed is left out.
func (c *ThresholdRuleCheck) Evaluate(ctx context.Context) (clearing.Evaluation, error) {
	realms, err := c.realmsFn(ctx)
	if err != nil {
		return clearing.Evaluation{}, fmt.Errorf("list realms: %w", err)
	}
	c.warnAboutUnknownRealms(realms)

	// Which groups hold one of the rule's slots. Without this the cap cannot
	// be applied, and guessing would open or drop alerts at random.
	open, err := c.open.ListOpenAlertsByCheck(ctx, c.tenantID, c.GetCheckType())
	if err != nil {
		return clearing.Evaluation{}, fmt.Errorf("list open alerts of rule %s: %w", c.rule.ID, err)
	}
	ev := clearing.Evaluation{TenantID: c.tenantID}
	holdsSlot := make(map[string]bool, len(open))
	for _, a := range open {
		// An alert in a realm the tenant no longer has, deleted in Keycloak
		// or no longer monitored, is never counted again. Left alone it would
		// stay open and hold its slot for good. Its realm counts as evaluated
		// with nothing found, so the alert resolves like one whose group
		// dropped below the threshold. With no realm known, a realm cannot be
		// told from one that is gone, and nothing is concluded.
		if len(realms) > 0 && !slices.Contains(realms, a.RealmName) {
			ev.MarkRealmEvaluated(a.RealmName)
			continue
		}
		// A summary is told by its ID, which no group's alert can have.
		if a.AlertID == c.alertID(a.RealmName, thresholdRuleOverflowKey) {
			continue
		}
		// An open alert that has since been silenced stays open, unannounced,
		// for as long as its group stays over the threshold. It gives up its
		// slot, or silencing the loudest groups would shut every other out.
		if c.silenced(a) {
			continue
		}
		holdsSlot[a.AlertID] = true
	}

	end := time.Now()
	start := end.Add(-c.rule.Window)

	var fresh []ruleCandidate
	truncated := map[string]bool{}
	for _, realm := range realms {
		if !c.rule.AppliesToRealm(realm) {
			continue
		}
		groups, err := c.counter.CountEventGroups(ctx, keycloak.EventGroupQuery{
			TenantID:   c.tenantID,
			Realm:      realm,
			EventTypes: c.rule.EventType,
			Errors:     c.rule.Error,
			ErrorsNot:  c.rule.ErrorNot,
			ClientIDs:  c.rule.ClientID,
			UserExists: c.rule.UserExists,
			GroupBy:    c.rule.GroupBy,
			Count:      c.rule.Count,
			From:       start,
			To:         end,
			Min:        int64(c.rule.Threshold),
			Limit:      thresholdRuleGroupLimit,
		})
		if err != nil {
			c.logger.Error("Failed to count events for threshold rule",
				"rule_id", c.rule.ID,
				"realm", realm,
				"error", err.Error())
			continue
		}
		truncated[realm] = len(groups) >= thresholdRuleGroupLimit
		if !truncated[realm] {
			// Cut off at the limit, a group missing from the result may still
			// be over the threshold: the realm's open alerts must not resolve
			// as cleared, so it does not count as evaluated.
			ev.MarkRealmEvaluated(realm)
		}

		for _, g := range groups {
			alert := c.groupAlert(realm, g)
			switch {
			case c.silenced(alert):
				// Passed on so the service counts the group as detected and
				// applies the silence itself. It takes no slot and is in no
				// summary: a silenced group must not crowd out one that is heard.
				ev.Alerts = append(ev.Alerts, alert)
			case holdsSlot[alert.AlertID]:
				ev.Alerts = append(ev.Alerts, alert)
			default:
				fresh = append(fresh, ruleCandidate{alert: alert, group: g})
			}
		}
	}

	// Free slots go to the largest new groups, across the tenant's realms.
	sort.SliceStable(fresh, func(i, j int) bool {
		if fresh[i].group.Count != fresh[j].group.Count {
			return fresh[i].group.Count > fresh[j].group.Count
		}
		return fresh[i].alert.AlertID < fresh[j].alert.AlertID
	})
	free := c.rule.MaxOpenAlerts - len(holdsSlot)

	// The rest are reported together, per realm, largest first.
	leftOver := map[string][]ruleCandidate{}
	for _, cand := range fresh {
		if free <= 0 {
			leftOver[cand.alert.RealmName] = append(leftOver[cand.alert.RealmName], cand)
			continue
		}
		ev.Alerts = append(ev.Alerts, cand.alert)
		if c.opensAnAlert(ctx, cand.alert, end) {
			free--
		}
	}
	for _, realm := range realms {
		if rest := leftOver[realm]; len(rest) > 0 {
			ev.Alerts = append(ev.Alerts, c.summaryAlert(realm, rest, truncated[realm]))
		}
	}

	return ev, nil
}

// warnAboutUnknownRealms warns about entries of the rule's realms list that
// are not among the tenant's realms: a typo, or a realm KMT does not monitor
// here. The rule counts nothing for them, and nothing else says so. It warns
// once per entry, and again if the realm appears for a while and then goes.
// With no realms known yet, there is nothing to compare against.
func (c *ThresholdRuleCheck) warnAboutUnknownRealms(known []string) {
	if len(c.rule.Realms) == 0 || len(known) == 0 {
		return
	}
	c.warnedMu.Lock()
	defer c.warnedMu.Unlock()
	if c.warnedRealms == nil {
		c.warnedRealms = map[string]bool{}
	}
	for _, realm := range c.rule.Realms {
		if slices.Contains(known, realm) {
			delete(c.warnedRealms, realm)
			continue
		}
		if !c.warnedRealms[realm] {
			c.warnedRealms[realm] = true
			c.logger.Warn("threshold rule names a realm the tenant does not have, so the rule counts nothing for it; realm names are matched exactly",
				"rule", c.rule.ID, "realm", realm, "tenant_id", c.tenantID)
		}
	}
}

// opensAnAlert reports whether saving alert leaves it open, and so uses one of
// the rule's slots. The service keeps the stored status of an alert that was
// marked ignored, and of one resolved by hand while its group stayed over the
// threshold: such a group is passed on as detected but opens nothing, and
// must not take a slot, poll after poll, from a group that would be heard.
// When the stored alert cannot be read the service skips it this run, so it
// opens nothing either.
func (c *ThresholdRuleCheck) opensAnAlert(ctx context.Context, alert *domain.Alert, now time.Time) bool {
	existing, err := c.open.GetAlertByID(ctx, c.tenantID, alert.AlertID)
	if err != nil {
		return errors.Is(err, alertspkg.ErrNotFound)
	}
	if existing == nil {
		return true
	}
	switch existing.Status {
	case domain.AlertStatusIgnored:
		return false
	case domain.AlertStatusResolved:
		return clearing.Reopens(existing, now, c.resolveAfter)
	default:
		return true
	}
}

func (c *ThresholdRuleCheck) silenced(alert *domain.Alert) bool {
	if c.silencer == nil {
		return false
	}
	silenced, _ := c.silencer.ShouldSilence(alert)
	return silenced
}

// countedThing names what the rule counts, for alert text.
func (c *ThresholdRuleCheck) countedThing() string {
	switch c.rule.Count {
	case config.ThresholdCountDistinctIPs:
		return "distinct IP addresses"
	case config.ThresholdCountDistinctUsers:
		return "distinct users"
	default:
		return "events"
	}
}

// selection describes the events the rule selects, for alert text.
func (c *ThresholdRuleCheck) selection() string {
	s := strings.Join(c.rule.EventType, ", ")
	if len(c.rule.Error) > 0 {
		s += " with error " + strings.Join(c.rule.Error, ", ")
	}
	if len(c.rule.ErrorNot) > 0 {
		s += " except error " + strings.Join(c.rule.ErrorNot, ", ")
	}
	if len(c.rule.ClientID) > 0 {
		s += " on client " + strings.Join(c.rule.ClientID, ", ")
	}
	if c.rule.UserExists {
		s += " for existing users"
	}
	return s
}

// groupLabel describes a group for alert text: "client 'app', user 'bob'".
// Empty for a rule that counts the realm as a whole.
func groupLabel(g keycloak.EventGroup) string {
	var parts []string
	if g.Client != "" {
		parts = append(parts, fmt.Sprintf("client '%s'", g.Client))
	}
	if g.User != "" {
		parts = append(parts, fmt.Sprintf("user '%s'", g.User))
	}
	if g.IP != "" {
		parts = append(parts, fmt.Sprintf("IP address '%s'", g.IP))
	}
	return strings.Join(parts, ", ")
}

func (c *ThresholdRuleCheck) title() string {
	if c.rule.Title != "" {
		return c.rule.Title
	}
	return c.rule.ID + ": threshold reached"
}

func (c *ThresholdRuleCheck) severity() domain.AlertSeverity {
	switch c.rule.Severity {
	case "info":
		return domain.AlertSeverityInfo
	case "critical":
		return domain.AlertSeverityCritical
	default:
		return domain.AlertSeverityWarning
	}
}

// baseMetadata is the metadata every alert of the rule carries. event_type is
// what a silence written as alert_type: "LOGIN_ERROR" matches on, so it is set
// only when the rule is about exactly that one type; any rule can be silenced
// by a field match on rule_id.
func (c *ThresholdRuleCheck) baseMetadata(realm string) map[string]any {
	m := map[string]any{
		"rule_id":    c.rule.ID,
		"tenant_id":  c.tenantID,
		"realm_name": realm,
		"threshold":  c.rule.Threshold,
		"window":     c.rule.Window.String(),
		"counting":   c.rule.Count,
	}
	if len(c.rule.EventType) == 1 && !strings.Contains(c.rule.EventType[0], "*") {
		m["event_type"] = c.rule.EventType[0]
	}
	return m
}

func (c *ThresholdRuleCheck) alertID(realm, group string) string {
	input := strings.Join([]string{c.rule.ID, c.tenantID, realm, group}, "\x00")
	hash := sha256.Sum256([]byte(input))
	return fmt.Sprintf("rule-%x", hash[:16])
}

// groupAlert builds the alert of one group over the threshold.
func (c *ThresholdRuleCheck) groupAlert(realm string, g keycloak.EventGroup) *domain.Alert {
	metadata := c.baseMetadata(realm)
	metadata["count"] = g.Count
	// The keys the silence matchers read.
	if g.Client != "" {
		metadata["client_id"] = g.Client
	}
	if g.User != "" {
		metadata["username"] = g.User
	}
	if g.IP != "" {
		metadata["ip_address"] = g.IP
	}
	metadataJSON, _ := json.Marshal(metadata)

	where := fmt.Sprintf("in realm '%s'", realm)
	resourceID := realm
	if label := groupLabel(g); label != "" {
		where += " for " + label
		resourceID = strings.Join(nonEmpty(g.Client, g.User, g.IP), " / ")
	}

	return &domain.Alert{
		TenantID:     c.tenantID,
		AlertID:      c.alertID(realm, strings.Join([]string{g.Client, g.User, g.IP}, "\x00")),
		Source:       domain.AlertSourceEvent,
		Type:         domain.AlertTypeSecurity,
		Severity:     c.severity(),
		Status:       domain.AlertStatusActive,
		Title:        c.title(),
		Description:  fmt.Sprintf("%d %s of %s %s within the last %s (threshold: %d).", g.Count, c.countedThing(), c.selection(), where, c.rule.Window, c.rule.Threshold),
		ResourceType: thresholdRuleResourceType,
		ResourceID:   resourceID,
		ResourceName: c.rule.ID,
		RealmName:    realm,
		CheckType:    c.GetCheckType(),
		Recommendation: "Review the matching events on the Events page for this realm and time range. " +
			"The alert resolves on its own once the count stays below the threshold.",
		Metadata: string(metadataJSON),
	}
}

// summaryAlert builds the one alert that stands for the groups in realm that
// are over the threshold but beyond the rule's cap, largest first.
func (c *ThresholdRuleCheck) summaryAlert(realm string, rest []ruleCandidate, truncated bool) *domain.Alert {
	top := make([]map[string]any, 0, thresholdRuleOverflowTop)
	var names []string
	for i, cand := range rest {
		if i == thresholdRuleOverflowTop {
			break
		}
		g := cand.group
		entry := map[string]any{"count": g.Count}
		if g.Client != "" {
			entry["client_id"] = g.Client
		}
		if g.User != "" {
			entry["username"] = g.User
		}
		if g.IP != "" {
			entry["ip_address"] = g.IP
		}
		top = append(top, entry)
		names = append(names, fmt.Sprintf("%s (%d)", groupLabel(g), g.Count))
	}

	metadata := c.baseMetadata(realm)
	metadata["summary"] = true
	metadata["overflow_groups"] = len(rest)
	metadata["overflow_truncated"] = truncated
	metadata["overflow_top"] = top
	metadata["max_open_alerts"] = c.rule.MaxOpenAlerts
	metadataJSON, _ := json.Marshal(metadata)

	noun := "groups"
	if len(rest) == 1 {
		noun = "group"
	}
	howMany := fmt.Sprintf("%d", len(rest))
	if truncated {
		howMany += " or more"
	}

	return &domain.Alert{
		TenantID: c.tenantID,
		AlertID:  c.alertID(realm, thresholdRuleOverflowKey),
		Source:   domain.AlertSourceEvent,
		Type:     domain.AlertTypeSecurity,
		Severity: c.severity(),
		Status:   domain.AlertStatusActive,
		Title:    fmt.Sprintf("%s: %s more %s over threshold", c.title(), howMany, noun),
		Description: fmt.Sprintf("%s more %s in realm '%s' reached %d %s of %s within the last %s, beyond the %d alerts this rule keeps open at once (max_open_alerts). Largest: %s.",
			howMany, noun, realm, c.rule.Threshold, c.countedThing(), c.selection(), c.rule.Window, c.rule.MaxOpenAlerts, strings.Join(names, "; ")),
		ResourceType: thresholdRuleResourceType,
		ResourceID:   thresholdRuleOverflowResource,
		ResourceName: c.rule.ID,
		RealmName:    realm,
		CheckType:    c.GetCheckType(),
		Recommendation: "Many groups reaching the threshold together usually means one cause, such as a password spray or an outage. " +
			"Review the matching events on the Events page for this realm and time range.",
		Metadata: string(metadataJSON),
	}
}

func nonEmpty(values ...string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}
