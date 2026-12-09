package config

import (
	"fmt"
	"strings"
)

// EventMonitorConfig configures the per-event monitor, which raises one alert
// per event type, realm and client with no threshold. It lives at
// keycloak.global.event_monitor.
//
// With the block left out the monitor behaves as it always has: it alerts on
// every event whose type contains ERROR, UPDATE or DELETE.
type EventMonitorConfig struct {
	// Enabled turns the monitor off when false. Unset means on, so a config
	// file written before the block existed keeps its alerts.
	Enabled *bool `mapstructure:"enabled"`
	// EventTypes, when not empty, are the only event types that alert, in
	// place of the ERROR, UPDATE and DELETE match. Exact names or patterns
	// with * for any run of characters.
	EventTypes []string `mapstructure:"event_types"`
}

// IsEnabled reports whether the monitor raises alerts at all.
func (c EventMonitorConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

// Listed reports whether EventTypes names eventType. It is false when the
// list is empty.
func (c EventMonitorConfig) Listed(eventType string) bool {
	for _, pattern := range c.EventTypes {
		if MatchPattern(pattern, eventType) {
			return true
		}
	}
	return false
}

// Normalize upper-cases EventTypes, as Keycloak writes event types, and
// rejects an entry that is empty or not a valid pattern.
func (c *EventMonitorConfig) Normalize() error {
	for i, entry := range c.EventTypes {
		if err := ValidatePattern(entry); err != nil {
			return fmt.Errorf("event_types: %w", err)
		}
		c.EventTypes[i] = strings.ToUpper(entry)
	}
	return nil
}

// ValidatePattern rejects a pattern that is empty or uses a character
// MatchPattern does not treat as a wildcard but an operator could expect to
// be one. Only * is a wildcard.
func ValidatePattern(pattern string) error {
	if pattern == "" {
		return fmt.Errorf(`pattern "" is empty`)
	}
	if strings.ContainsAny(pattern, `?[]\`) {
		return fmt.Errorf(`pattern %q: only * is a wildcard; ?, [, ] and \ are not allowed`, pattern)
	}
	return nil
}

// MatchPattern reports whether the whole of value matches pattern, in which
// * stands for any run of characters, including none.
func MatchPattern(pattern, value string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == value
	}
	first, last := parts[0], parts[len(parts)-1]
	if !strings.HasPrefix(value, first) {
		return false
	}
	value = value[len(first):]
	if len(value) < len(last) || !strings.HasSuffix(value, last) {
		return false
	}
	value = value[:len(value)-len(last)]
	for _, part := range parts[1 : len(parts)-1] {
		i := strings.Index(value, part)
		if i < 0 {
			return false
		}
		value = value[i+len(part):]
	}
	return true
}

// PatternsOverlap reports whether some value matches both patterns, each in
// the grammar of MatchPattern. A name is a pattern that matches itself.
func PatternsOverlap(a, b string) bool {
	// reach[j] says whether a[i:] and b[j:] have a value in common, for the
	// row i being filled, from the ends of both patterns backwards.
	reach := make([]bool, len(b)+1)
	next := make([]bool, len(b)+1)
	for i := len(a); i >= 0; i-- {
		for j := len(b); j >= 0; j-- {
			switch {
			case i == len(a) && j == len(b):
				reach[j] = true
			case i < len(a) && a[i] == '*':
				// a's * matches nothing, or takes one more piece of b.
				reach[j] = next[j] || (j < len(b) && reach[j+1])
			case j < len(b) && b[j] == '*':
				reach[j] = reach[j+1] || (i < len(a) && next[j])
			case i < len(a) && j < len(b) && a[i] == b[j]:
				reach[j] = next[j+1]
			default:
				reach[j] = false
			}
		}
		reach, next = next, reach
	}
	return next[0]
}
