package keycloak

import "time"

// UnknownClientGroup stands for the client in a count grouped by client when
// Keycloak rejected the events because no such client exists. Anyone can send
// a request naming any client_id without authenticating, and Keycloak records
// the name as sent, so every made-up name would otherwise be a group of its
// own.
const UnknownClientGroup = "(unknown client)"

// ClientNotFoundError is the error Keycloak records for a request naming a
// client the realm does not have.
const ClientNotFoundError = "client_not_found"

// Fields a count of events can be grouped by.
const (
	EventGroupByClient = "client"
	EventGroupByUser   = "user"
	EventGroupByIP     = "ip"
)

// What a count of events counts.
const (
	EventCountEvents        = "events"
	EventCountDistinctIPs   = "distinct_ips"
	EventCountDistinctUsers = "distinct_users"
)

// EventGroupQuery selects a realm's stored events and says how to count them.
// In EventTypes, Errors and ErrorsNot a * stands for any run of characters;
// every other character is literal.
type EventGroupQuery struct {
	TenantID string
	Realm    string
	// EventTypes is required: the event types to count.
	EventTypes []string
	// Errors keeps only events with one of these errors; ErrorsNot drops
	// events with one of them. Empty means no filter.
	Errors    []string
	ErrorsNot []string
	// ClientIDs keeps only events of these clients. Exact.
	ClientIDs []string
	// UserExists keeps only events Keycloak tied to a user.
	UserExists bool
	// GroupBy counts separately per value of these fields: client, user (the
	// username, lower-cased) or ip. Events with no value for a grouped field
	// are left out. Empty counts all selected events as one group.
	GroupBy []string
	// Count is events (the default), distinct_ips or distinct_users.
	Count string
	// From and To bound the events' time, both inclusive.
	From, To time.Time
	// Min leaves out groups counting less.
	Min int64
	// Limit caps the groups returned, largest first. Zero means no cap.
	Limit int
}

// EventGroup is one group's count. Client, User and IP are set only for the
// fields the query grouped by.
type EventGroup struct {
	Client string
	User   string
	IP     string
	Count  int64
}
