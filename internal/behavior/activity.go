package behavior

import (
	"encoding/json"
	"sort"
	"strings"
	"time"

	"vibecockpit/internal/provider"
)

type ActivityOptions struct {
	Since    time.Time
	Until    time.Time
	Bucket   time.Duration
	Query    string
	Provider string
	Category string
}

type ActivityBucket struct {
	Start    time.Time         `json:"start"`
	Category string            `json:"category"`
	Count    int               `json:"count"`
	Errors   int               `json:"errors"`
	Sessions []ActivitySession `json:"sessions,omitempty"`
}

type ActivitySession struct {
	Provider  string `json:"provider"`
	SessionID string `json:"sessionId"`
}

type ResourceFacet struct {
	Kind      string `json:"kind"`
	Value     string `json:"value"`
	Count     int    `json:"count"`
	Sensitive bool   `json:"sensitive,omitempty"`
}

type Activity struct {
	Bucket     string            `json:"bucket"`
	Buckets    []ActivityBucket  `json:"buckets"`
	Sessions   []ActivitySession `json:"sessions,omitempty"`
	Paths      []ResourceFacet   `json:"paths"`
	Domains    []ResourceFacet   `json:"domains"`
	Matched    int               `json:"matched"`
	RangeStart time.Time         `json:"rangeStart,omitempty"`
	RangeEnd   time.Time         `json:"rangeEnd,omitempty"`
}

func (s *Service) Activity(options ActivityOptions) (Activity, error) {
	if options.Bucket <= 0 {
		options.Bucket = 24 * time.Hour
	}
	result := Activity{Bucket: bucketLabel(options.Bucket), Buckets: []ActivityBucket{}, Paths: []ResourceFacet{}, Domains: []ResourceFacet{}}
	query := "SELECT event_json FROM behavior_events WHERE kind = 'tool_call'"
	args := make([]any, 0, 3)
	if options.Provider != "" {
		query += " AND provider = ?"
		args = append(args, options.Provider)
	}
	if !options.Since.IsZero() {
		query += " AND timestamp >= ?"
		args = append(args, options.Since.Format(time.RFC3339Nano))
	}
	if !options.Until.IsZero() {
		query += " AND timestamp <= ?"
		args = append(args, options.Until.Format(time.RFC3339Nano))
	}
	query += " ORDER BY timestamp"
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	buckets := make(map[string]*ActivityBucket)
	bucketSessions := make(map[string]map[string]ActivitySession)
	pathCounts := make(map[string]*ResourceFacet)
	domainCounts := make(map[string]*ResourceFacet)
	sessionRefs := make(map[string]ActivitySession)
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return result, err
		}
		var event provider.Event
		if json.Unmarshal([]byte(raw), &event) != nil || !activityMatches(event, options) {
			continue
		}
		start := truncateActivityTime(event.Timestamp, options.Bucket)
		category := event.ToolCategory
		if category == "" {
			category = "other"
		}
		key := start.Format(time.RFC3339) + "\x00" + category
		bucket := buckets[key]
		if bucket == nil {
			bucket = &ActivityBucket{Start: start, Category: category}
			buckets[key] = bucket
		}
		bucket.Count++
		if event.Status == "error" {
			bucket.Errors++
		}
		if bucketSessions[key] == nil {
			bucketSessions[key] = make(map[string]ActivitySession)
		}
		bucketSessions[key][event.Provider+"\x00"+event.SessionID] = ActivitySession{Provider: event.Provider, SessionID: event.SessionID}
		result.Matched++
		sessionRefs[event.Provider+"\x00"+event.SessionID] = ActivitySession{Provider: event.Provider, SessionID: event.SessionID}
		if result.RangeStart.IsZero() || event.Timestamp.Before(result.RangeStart) {
			result.RangeStart = event.Timestamp
		}
		if event.Timestamp.After(result.RangeEnd) {
			result.RangeEnd = event.Timestamp
		}
		for _, path := range event.ResourcePaths {
			addResourceFacet(pathCounts, "path", path, event.Sensitive)
		}
		for _, domain := range event.ExternalDomains {
			addResourceFacet(domainCounts, "domain", domain, false)
		}
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	for _, bucket := range buckets {
		key := bucket.Start.Format(time.RFC3339) + "\x00" + bucket.Category
		for _, session := range bucketSessions[key] {
			bucket.Sessions = append(bucket.Sessions, session)
		}
		sort.Slice(bucket.Sessions, func(i, j int) bool {
			if bucket.Sessions[i].Provider == bucket.Sessions[j].Provider {
				return bucket.Sessions[i].SessionID < bucket.Sessions[j].SessionID
			}
			return bucket.Sessions[i].Provider < bucket.Sessions[j].Provider
		})
		result.Buckets = append(result.Buckets, *bucket)
	}
	sort.Slice(result.Buckets, func(i, j int) bool {
		if result.Buckets[i].Start.Equal(result.Buckets[j].Start) {
			return result.Buckets[i].Category < result.Buckets[j].Category
		}
		return result.Buckets[i].Start.Before(result.Buckets[j].Start)
	})
	result.Paths = sortedFacets(pathCounts, 60)
	result.Domains = sortedFacets(domainCounts, 60)
	for _, session := range sessionRefs {
		result.Sessions = append(result.Sessions, session)
	}
	sort.Slice(result.Sessions, func(i, j int) bool {
		if result.Sessions[i].Provider == result.Sessions[j].Provider {
			return result.Sessions[i].SessionID < result.Sessions[j].SessionID
		}
		return result.Sessions[i].Provider < result.Sessions[j].Provider
	})
	return result, nil
}

func activityMatches(event provider.Event, options ActivityOptions) bool {
	if !options.Since.IsZero() && event.Timestamp.Before(options.Since) {
		return false
	}
	if !options.Until.IsZero() && event.Timestamp.After(options.Until) {
		return false
	}
	if options.Provider != "" && event.Provider != options.Provider {
		return false
	}
	if options.Category != "" && event.ToolCategory != options.Category {
		return false
	}
	if options.Query == "" {
		return true
	}
	searchable := []string{event.ToolName, event.ToolNamespace, event.Provider, event.ToolCategory}
	searchable = append(searchable, event.ResourcePaths...)
	searchable = append(searchable, event.ExternalDomains...)
	return fuzzyResourceFields(searchable, options.Query)
}

func fuzzyResourceFields(values []string, query string) bool {
	for _, token := range strings.Fields(strings.ToLower(query)) {
		matched := false
		for _, value := range values {
			if fuzzyResourceToken(strings.ToLower(value), token) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func fuzzyResourceToken(value, token string) bool {
	if strings.Contains(value, token) {
		return true
	}
	needle := []rune(token)
	position, first, last := 0, -1, -1
	for index, char := range []rune(value) {
		if position < len(needle) && char == needle[position] {
			if first < 0 {
				first = index
			}
			last = index
			position++
		}
	}
	return position == len(needle) && last-first <= len(needle)*2+2
}

func truncateActivityTime(value time.Time, bucket time.Duration) time.Time {
	if bucket >= 24*time.Hour {
		year, month, day := value.Date()
		return time.Date(year, month, day, 0, 0, 0, 0, value.Location())
	}
	return value.Truncate(bucket)
}

func bucketLabel(bucket time.Duration) string {
	if bucket >= 7*24*time.Hour {
		return "week"
	}
	if bucket >= 24*time.Hour {
		return "day"
	}
	return "hour"
}

func addResourceFacet(facets map[string]*ResourceFacet, kind, value string, sensitive bool) {
	if facets[value] == nil {
		facets[value] = &ResourceFacet{Kind: kind, Value: value, Sensitive: sensitive}
	}
	facets[value].Count++
	facets[value].Sensitive = facets[value].Sensitive || sensitive
}

func sortedFacets(facets map[string]*ResourceFacet, limit int) []ResourceFacet {
	result := make([]ResourceFacet, 0, len(facets))
	for _, facet := range facets {
		result = append(result, *facet)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Count == result[j].Count {
			return result[i].Value < result[j].Value
		}
		return result[i].Count > result[j].Count
	})
	if len(result) > limit {
		result = result[:limit]
	}
	return result
}
