package collaboration

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// CapabilityPolicy is the conversation-level guardrail for agent turns.
// RequireApproval keeps risky actions human-gated; Denied blocks them before
// an agent is started. The conservative default requires approval for every
// known risky capability.
type CapabilityPolicy struct {
	RequireApproval []string `json:"requireApproval,omitempty"`
	Denied          []string `json:"denied,omitempty"`
	// Watchers receive new root messages in a channel or group without an
	// explicit mention. They are still limited to the conversation's members.
	Watchers      []string `json:"watchers,omitempty"`
	WatcherEvents []string `json:"watcherEvents,omitempty"`
}

var watcherEventNames = map[string]struct{}{
	"message": {}, "reaction": {}, "schedule": {}, "webhook": {}, "finding": {},
}

func DefaultCapabilityPolicy() CapabilityPolicy {
	values := make([]string, 0, len(approvalCapabilityNames))
	for value := range approvalCapabilityNames {
		values = append(values, value)
	}
	sort.Strings(values)
	return CapabilityPolicy{RequireApproval: values}
}

func NormalizeCapabilityPolicy(policy CapabilityPolicy) (CapabilityPolicy, error) {
	requireApproval, err := NormalizeApprovalCapabilities(policy.RequireApproval)
	if err != nil {
		return CapabilityPolicy{}, fmt.Errorf("requireApproval: %w", err)
	}
	denied, err := NormalizeApprovalCapabilities(policy.Denied)
	if err != nil {
		return CapabilityPolicy{}, fmt.Errorf("denied: %w", err)
	}
	deniedSet := make(map[string]struct{}, len(denied))
	for _, capability := range denied {
		deniedSet[capability] = struct{}{}
	}
	for _, capability := range requireApproval {
		if _, ok := deniedSet[capability]; ok {
			return CapabilityPolicy{}, fmt.Errorf("capability %q cannot be both required and denied", capability)
		}
	}
	watcherEvents, err := normalizeWatcherEvents(policy.WatcherEvents)
	if err != nil {
		return CapabilityPolicy{}, fmt.Errorf("watcherEvents: %w", err)
	}
	return CapabilityPolicy{RequireApproval: requireApproval, Denied: denied, Watchers: normalizeWatchers(policy.Watchers), WatcherEvents: watcherEvents}, nil
}

func normalizeWatcherEvents(values []string) ([]string, error) {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			continue
		}
		if _, ok := watcherEventNames[value]; !ok {
			return nil, fmt.Errorf("unknown event %q", value)
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result, nil
}

// Watches reports whether an event type should activate the configured watcher roster.
func (p CapabilityPolicy) Watches(event string) bool {
	if len(p.WatcherEvents) == 0 {
		return true
	}
	event = strings.ToLower(strings.TrimSpace(event))
	for _, configured := range p.WatcherEvents {
		if configured == event {
			return true
		}
	}
	return false
}

func normalizeWatchers(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		key := strings.ToLower(value)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func (p CapabilityPolicy) ApprovalCapabilities(requested []string) ([]string, []string) {
	approval := make(map[string]struct{}, len(p.RequireApproval))
	denied := make(map[string]struct{}, len(p.Denied))
	for _, capability := range p.RequireApproval {
		approval[capability] = struct{}{}
	}
	for _, capability := range p.Denied {
		denied[capability] = struct{}{}
	}
	var requires, blocked []string
	for _, capability := range requested {
		if _, ok := denied[capability]; ok {
			blocked = append(blocked, capability)
			continue
		}
		if _, ok := approval[capability]; ok {
			requires = append(requires, capability)
		}
	}
	return uniqueCapabilities(requires), uniqueCapabilities(blocked)
}

func uniqueCapabilities(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func encodeCapabilityPolicy(policy CapabilityPolicy) (string, error) {
	normalized, err := NormalizeCapabilityPolicy(policy)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(normalized)
	return string(data), err
}

func decodeCapabilityPolicy(raw string) CapabilityPolicy {
	if strings.TrimSpace(raw) == "" {
		return DefaultCapabilityPolicy()
	}
	var policy CapabilityPolicy
	if json.Unmarshal([]byte(raw), &policy) != nil {
		return DefaultCapabilityPolicy()
	}
	normalized, err := NormalizeCapabilityPolicy(policy)
	if err != nil {
		return DefaultCapabilityPolicy()
	}
	return normalized
}

func policyUpdateRole(role string) bool {
	return role == "owner" || role == "admin"
}

var errPolicyAccessDenied = errors.New("conversation policy requires owner or admin")
