// Package postgres provides PostgreSQL implementations of keycloak repository interfaces.
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/DefensePoint/keycloak-monitoring/internal/domain"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/DefensePoint/keycloak-monitoring/internal/keycloak"
	"github.com/DefensePoint/keycloak-monitoring/pkg/database"
)

// EventRepository implements keycloak.EventRepository using GORM.
type EventRepository struct {
	db *gorm.DB
}

// NewEventRepository creates a new EventRepository.
func NewEventRepository(db *gorm.DB) *EventRepository {
	return &EventRepository{db: db}
}

// GetEvents returns events for a tenant.
func (r *EventRepository) GetEvents(ctx context.Context, tenantID string, limit, offset int) ([]*domain.KeycloakEvent, error) {
	var dbEvents []*database.KeycloakEvent

	query := r.db.WithContext(ctx).
		Where("tenant_id = ?", tenantID).
		Order("time DESC")

	if limit > 0 {
		query = query.Limit(limit)
	}
	if offset > 0 {
		query = query.Offset(offset)
	}

	if err := query.Find(&dbEvents).Error; err != nil {
		return nil, fmt.Errorf("failed to get events: %w", err)
	}

	return convertDBEventsToDomain(dbEvents), nil
}

// GetEventsByRealm returns events for a specific realm.
func (r *EventRepository) GetEventsByRealm(ctx context.Context, tenantID, realmName string, from, to time.Time, limit, offset int) ([]*domain.KeycloakEvent, error) {
	var dbEvents []*database.KeycloakEvent

	query := r.db.WithContext(ctx).
		Where("tenant_id = ? AND realm_name = ? AND time >= ? AND time <= ?", tenantID, realmName, from, to).
		Order("time DESC")

	if limit > 0 {
		query = query.Limit(limit)
	}
	if offset > 0 {
		query = query.Offset(offset)
	}

	if err := query.Find(&dbEvents).Error; err != nil {
		return nil, fmt.Errorf("failed to get events by realm: %w", err)
	}

	return convertDBEventsToDomain(dbEvents), nil
}

// GetEventsByType returns events of a specific type within one realm.
func (r *EventRepository) GetEventsByType(ctx context.Context, tenantID, realmName, eventType string, from, to time.Time, limit, offset int) ([]*domain.KeycloakEvent, error) {
	var dbEvents []*database.KeycloakEvent

	query := r.db.WithContext(ctx).
		Where("tenant_id = ? AND realm_name = ? AND event_type = ? AND time >= ? AND time <= ?", tenantID, realmName, eventType, from, to).
		Order("time DESC")

	if limit > 0 {
		query = query.Limit(limit)
	}
	if offset > 0 {
		query = query.Offset(offset)
	}

	if err := query.Find(&dbEvents).Error; err != nil {
		return nil, fmt.Errorf("failed to get events by type: %w", err)
	}

	return convertDBEventsToDomain(dbEvents), nil
}

// GetEventsByTimeRange returns events within a time range.
func (r *EventRepository) GetEventsByTimeRange(ctx context.Context, tenantID string, from, to time.Time, limit, offset int) ([]*domain.KeycloakEvent, error) {
	var dbEvents []*database.KeycloakEvent

	query := r.db.WithContext(ctx).
		Where("tenant_id = ? AND time >= ? AND time <= ?", tenantID, from, to).
		Order("time DESC")

	if limit > 0 {
		query = query.Limit(limit)
	}
	if offset > 0 {
		query = query.Offset(offset)
	}

	if err := query.Find(&dbEvents).Error; err != nil {
		return nil, fmt.Errorf("failed to get events by time range: %w", err)
	}

	return convertDBEventsToDomain(dbEvents), nil
}

// CountEvents returns the total count of events.
func (r *EventRepository) CountEvents(ctx context.Context, tenantID string) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&database.KeycloakEvent{}).
		Where("tenant_id = ?", tenantID).
		Count(&count).Error

	if err != nil {
		return 0, fmt.Errorf("failed to count events: %w", err)
	}

	return count, nil
}

// storedEventIDsChunk bounds the ids per StoredEventIDs query.
const storedEventIDsChunk = 1000

// legacyEventIDPattern matches the ids the poller made before hashing them:
// the realm id, the epoch milliseconds and the type. Keycloak's own ids are
// UUIDs and do not match; event types can hold digits (OAUTH2_DEVICE_AUTH).
const legacyEventIDPattern = `-[0-9]{12,}-[A-Z0-9_]+$`

// StoredEventIDs returns which of ids the tenant has keycloak_events rows
// stored under with a time from from to to. A row's time is its event's own,
// so the range keeps the query to the primary key and the chunks it covers.
func (r *EventRepository) StoredEventIDs(ctx context.Context, tenantID string, ids []string, from, to time.Time) (map[string]bool, error) {
	stored := make(map[string]bool)
	for start := 0; start < len(ids); start += storedEventIDsChunk {
		end := min(start+storedEventIDsChunk, len(ids))
		var found []string
		if err := r.db.WithContext(ctx).Model(&database.KeycloakEvent{}).
			Where("tenant_id = ? AND time BETWEEN ? AND ? AND event_id IN ?", tenantID, from, to, ids[start:end]).
			Distinct().Pluck("event_id", &found).Error; err != nil {
			return nil, fmt.Errorf("failed to look up stored event ids: %w", err)
		}
		for _, id := range found {
			stored[id] = true
		}
	}
	return stored, nil
}

// IDlessEventTimes returns the times of the tenant's newest events at or
// after since stored under an id the poller made for an event Keycloak gave
// none: one under a legacy id and one under a "kcev-" hash, zero if none.
func (r *EventRepository) IDlessEventTimes(ctx context.Context, tenantID string, since time.Time) (legacy, hashed time.Time, err error) {
	// max over no rows is NULL, the usual case for a tenant whose Keycloak
	// always returned ids.
	var l, h sql.NullTime
	err = r.db.WithContext(ctx).Model(&database.KeycloakEvent{}).
		Where("tenant_id = ? AND time >= ?", tenantID, since).
		Where("event_id LIKE 'kcev-%' OR event_id ~ ?", legacyEventIDPattern).
		Select("max(time) FILTER (WHERE event_id ~ ?), max(time) FILTER (WHERE event_id LIKE 'kcev-%')", legacyEventIDPattern).
		Row().Scan(&l, &h)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("failed to look up events stored without a Keycloak id: %w", err)
	}
	if l.Valid {
		legacy = l.Time
	}
	if h.Valid {
		hashed = h.Time
	}
	return legacy, hashed, nil
}

// HasRealmEvents reports whether the tenant has any event stored for the realm.
func (r *EventRepository) HasRealmEvents(ctx context.Context, tenantID, realmName string) (bool, error) {
	var found []string
	if err := r.db.WithContext(ctx).Model(&database.KeycloakEvent{}).
		Where("tenant_id = ? AND realm_name = ?", tenantID, realmName).
		Limit(1).Pluck("event_id", &found).Error; err != nil {
		return false, fmt.Errorf("failed to look up whether the realm has stored events: %w", err)
	}
	return len(found) > 0, nil
}

// CountEventsByType counts events by type within a time range.
func (r *EventRepository) CountEventsByType(ctx context.Context, tenantID, realmName, eventType string, from, to time.Time) (int64, error) {
	var count int64

	query := r.db.WithContext(ctx).Model(&database.KeycloakEvent{}).
		Where("tenant_id = ?", tenantID)

	if realmName != "" {
		query = query.Where("realm_name = ?", realmName)
	}
	if eventType != "" {
		query = query.Where("event_type = ?", eventType)
	}
	if !from.IsZero() {
		query = query.Where("time >= ?", from)
	}
	if !to.IsZero() {
		query = query.Where("time <= ?", to)
	}

	if err := query.Count(&count).Error; err != nil {
		return 0, fmt.Errorf("failed to count events by type: %w", err)
	}

	return count, nil
}

// CountAMFAFallbackLogins counts the realm's logins from from to to that the
// AMFA plugin handled without the engine's decision. A login is identified by
// its amfa_event_id, which its LOGIN_ERROR for a wrong code and its LOGIN
// share, or by the event's own id when it has none.
func (r *EventRepository) CountAMFAFallbackLogins(ctx context.Context, tenantID, realmName string, from, to time.Time) (keycloak.AMFAFallbackCounts, error) {
	var rows []struct {
		Source string
		Logins int64
	}
	err := r.db.WithContext(ctx).Model(&database.KeycloakEvent{}).
		Select("details->>'decision_source' AS source, "+
			"COUNT(DISTINCT COALESCE(NULLIF(details->>'amfa_event_id', ''), event_id)) AS logins").
		Where("tenant_id = ? AND realm_name = ? AND time >= ? AND time <= ?", tenantID, realmName, from, to).
		Where("details->>'decision_source' IN ?",
			[]string{keycloak.DecisionSourceFallback, keycloak.DecisionSourceUnreachableDeny}).
		Group("details->>'decision_source'").
		Scan(&rows).Error
	if err != nil {
		return keycloak.AMFAFallbackCounts{}, fmt.Errorf("failed to count AMFA fallback logins: %w", err)
	}

	var counts keycloak.AMFAFallbackCounts
	for _, row := range rows {
		switch row.Source {
		case keycloak.DecisionSourceFallback:
			counts.Fallback = row.Logins
		case keycloak.DecisionSourceUnreachableDeny:
			counts.Refused = row.Logins
		}
	}
	return counts, nil
}

// SaveEvent saves a single event.
func (r *EventRepository) SaveEvent(ctx context.Context, event *domain.KeycloakEvent) error {
	dbEvent := convertDomainEventToDB(event)

	result := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "time"}, {Name: "event_id"}},
		DoNothing: true,
	}).Create(dbEvent)

	if result.Error != nil {
		return fmt.Errorf("failed to save event: %w", result.Error)
	}

	return nil
}

// saveEventsBatchSize caps the rows per INSERT. The database client caches a
// prepared statement per distinct SQL text, and an INSERT's text changes with
// its row count, so unbounded batches cached a statement for every size seen.
const saveEventsBatchSize = 100

// SaveEvents saves multiple events.
func (r *EventRepository) SaveEvents(ctx context.Context, events []*domain.KeycloakEvent) error {
	if len(events) == 0 {
		return nil
	}

	dbEvents := make([]*database.KeycloakEvent, len(events))
	for i, e := range events {
		dbEvents[i] = convertDomainEventToDB(e)
	}

	result := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "time"}, {Name: "event_id"}},
		DoNothing: true,
	}).CreateInBatches(&dbEvents, saveEventsBatchSize)

	if result.Error != nil {
		return fmt.Errorf("failed to save events: %w", result.Error)
	}

	return nil
}

// DeleteEventsBefore deletes events before a given time.
func (r *EventRepository) DeleteEventsBefore(ctx context.Context, tenantID string, before time.Time) (int64, error) {
	result := r.db.WithContext(ctx).
		Where("tenant_id = ? AND time < ?", tenantID, before).
		Delete(&database.KeycloakEvent{})

	if result.Error != nil {
		return 0, fmt.Errorf("failed to delete events: %w", result.Error)
	}

	return result.RowsAffected, nil
}

// convertDBEventsToDomain converts database events to domain events.
func convertDBEventsToDomain(dbEvents []*database.KeycloakEvent) []*domain.KeycloakEvent {
	events := make([]*domain.KeycloakEvent, len(dbEvents))
	for i, e := range dbEvents {
		events[i] = convertDBEventToDomain(e)
	}
	return events
}

// convertDBEventToDomain converts a single database event to domain event.
func convertDBEventToDomain(e *database.KeycloakEvent) *domain.KeycloakEvent {
	var details map[string]string
	if len(e.Details) > 0 {
		_ = json.Unmarshal(e.Details, &details)
	}

	return &domain.KeycloakEvent{
		TenantID:   e.TenantID,
		EventID:    e.EventID,
		Time:       e.Time,
		RealmID:    e.RealmID,
		RealmName:  e.RealmName,
		ClientID:   e.ClientID,
		SessionID:  e.SessionID,
		IPAddress:  e.IPAddress,
		EventType:  e.EventType,
		EventError: e.EventError,
		UserID:     e.UserID,
		Username:   e.Username,
		Email:      e.Email,
		Details:    details,
		Success:    e.Success,
	}
}

// convertDomainEventToDB converts a domain event to database event.
func convertDomainEventToDB(e *domain.KeycloakEvent) *database.KeycloakEvent {
	var detailsJSON []byte
	if e.Details != nil {
		detailsJSON, _ = json.Marshal(e.Details)
	}

	return &database.KeycloakEvent{
		TenantID:   e.TenantID,
		Time:       e.Time,
		EventID:    e.EventID,
		RealmID:    e.RealmID,
		RealmName:  e.RealmName,
		ClientID:   e.ClientID,
		SessionID:  e.SessionID,
		IPAddress:  e.IPAddress,
		EventType:  e.EventType,
		EventError: e.EventError,
		UserID:     e.UserID,
		Username:   e.Username,
		Email:      e.Email,
		Details:    detailsJSON,
		Success:    e.Success,
	}
}

// Ensure EventRepository implements keycloak.EventRepository
var _ keycloak.EventRepository = (*EventRepository)(nil)
