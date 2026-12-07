package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/DefensePoint/keycloak-monitoring/internal/keycloak"
)

// Group expressions. A user is the username attempted, lower-cased so "Bob"
// and "bob" are one user. Requests naming a client the realm does not have
// all share one group; see keycloak.UnknownClientGroup.
const (
	eventGroupClientExpr = "CASE WHEN event_error = '" + keycloak.ClientNotFoundError + "' THEN '" + keycloak.UnknownClientGroup + "' ELSE COALESCE(client_id, '') END"
	eventGroupUserExpr   = "lower(COALESCE(username, ''))"
	eventGroupIPExpr     = "COALESCE(ip_address, '')"
)

// CountEventGroups counts the stored events q selects, per group, and returns
// the groups counting at least q.Min, largest first.
func (r *EventRepository) CountEventGroups(ctx context.Context, q keycloak.EventGroupQuery) ([]keycloak.EventGroup, error) {
	if len(q.EventTypes) == 0 {
		return nil, fmt.Errorf("failed to count event groups: no event types given")
	}

	var countExpr string
	switch q.Count {
	case "", keycloak.EventCountEvents:
		countExpr = "COUNT(*)"
	case keycloak.EventCountDistinctIPs:
		countExpr = "COUNT(DISTINCT NULLIF(" + eventGroupIPExpr + ", ''))"
	case keycloak.EventCountDistinctUsers:
		countExpr = "COUNT(DISTINCT NULLIF(" + eventGroupUserExpr + ", ''))"
	default:
		return nil, fmt.Errorf("failed to count event groups: unknown count %q", q.Count)
	}

	// Every value reaches the statement as a parameter; only the fixed
	// expressions above are written into it.
	selects := make([]string, 0, 4)
	var groups, order []string
	where := []string{"tenant_id = ?", "realm_name = ?", "time >= ?", "time <= ?"}
	args := []any{q.TenantID, q.Realm, q.From, q.To}

	for _, field := range q.GroupBy {
		var expr, alias string
		switch field {
		case keycloak.EventGroupByClient:
			expr, alias = eventGroupClientExpr, "group_client"
		case keycloak.EventGroupByUser:
			expr, alias = eventGroupUserExpr, "group_user"
		case keycloak.EventGroupByIP:
			expr, alias = eventGroupIPExpr, "group_ip"
		default:
			return nil, fmt.Errorf("failed to count event groups: unknown group_by %q", field)
		}
		selects = append(selects, expr+" AS "+alias)
		groups = append(groups, expr)
		order = append(order, alias+" ASC")
		where = append(where, expr+" <> ''")
	}
	selects = append(selects, countExpr+" AS group_count")

	cond, condArgs := eventPatternCondition("event_type", q.EventTypes)
	where, args = append(where, cond), append(args, condArgs...)
	if len(q.Errors) > 0 {
		cond, condArgs = eventPatternCondition("COALESCE(event_error, '')", q.Errors)
		where, args = append(where, cond), append(args, condArgs...)
	}
	if len(q.ErrorsNot) > 0 {
		cond, condArgs = eventPatternCondition("COALESCE(event_error, '')", q.ErrorsNot)
		where, args = append(where, "NOT "+cond), append(args, condArgs...)
	}
	if len(q.ClientIDs) > 0 {
		where, args = append(where, "client_id IN ?"), append(args, q.ClientIDs)
	}
	if q.UserExists {
		where = append(where, "COALESCE(user_id, '') <> ''")
	}

	stmt := "SELECT " + strings.Join(selects, ", ") +
		" FROM keycloak_events WHERE " + strings.Join(where, " AND ")
	if len(groups) > 0 {
		stmt += " GROUP BY " + strings.Join(groups, ", ")
	}
	stmt += " HAVING " + countExpr + " >= ?"
	args = append(args, q.Min)
	stmt += " ORDER BY " + strings.Join(append([]string{"group_count DESC"}, order...), ", ")
	if q.Limit > 0 {
		stmt += " LIMIT ?"
		args = append(args, q.Limit)
	}

	var rows []struct {
		GroupClient string
		GroupUser   string
		GroupIP     string `gorm:"column:group_ip"`
		GroupCount  int64
	}
	if err := r.db.WithContext(ctx).Raw(stmt, args...).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to count event groups: %w", err)
	}

	out := make([]keycloak.EventGroup, 0, len(rows))
	for _, row := range rows {
		out = append(out, keycloak.EventGroup{Client: row.GroupClient, User: row.GroupUser, IP: row.GroupIP, Count: row.GroupCount})
	}
	return out, nil
}

// eventPatternCondition returns a condition that holds when column matches
// one of patterns, in which * stands for any run of characters, and the
// condition's parameters. patterns must not be empty.
func eventPatternCondition(column string, patterns []string) (string, []any) {
	var exact []string
	var parts []string
	var args []any
	for _, p := range patterns {
		if strings.Contains(p, "*") {
			parts = append(parts, column+` LIKE ? ESCAPE '\'`)
			args = append(args, likePattern(p))
		} else {
			exact = append(exact, p)
		}
	}
	if len(exact) > 0 {
		// Exact values first, so their parameter comes first too.
		parts = append([]string{column + " IN ?"}, parts...)
		args = append([]any{exact}, args...)
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

// likePattern turns a * pattern into a LIKE pattern, keeping every other
// character literal.
func likePattern(pattern string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`, `*`, `%`).Replace(pattern)
}
