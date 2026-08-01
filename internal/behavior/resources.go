package behavior

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"vibecockpit/internal/provider"
)

var resourceURLPattern = regexp.MustCompile("(?i)https?://[^\\s\"'<>]+")
var commandPathPattern = regexp.MustCompile("(?:^|\\s)(~?/[^\\s\"']+|\\.{1,2}/[^\\s\"']+)")

func enrichEventResources(event *provider.Event) {
	if event.Kind != provider.EventToolCall || len(event.Arguments) == 0 {
		return
	}
	paths := make(map[string]bool)
	domains := make(map[string]bool)
	walkResources("", event.Arguments, paths, domains)
	event.ResourcePaths = sortedResourceKeys(paths)
	event.ExternalDomains = sortedResourceKeys(domains)
	for _, path := range event.ResourcePaths {
		if sensitivePath(path) {
			event.Sensitive = true
			break
		}
	}
}

func walkResources(key string, value any, paths, domains map[string]bool) {
	switch typed := value.(type) {
	case map[string]any:
		for childKey, child := range typed {
			walkResources(strings.ToLower(childKey), child, paths, domains)
		}
	case []any:
		for _, child := range typed {
			walkResources(key, child, paths, domains)
		}
	case string:
		for _, match := range resourceURLPattern.FindAllString(typed, -1) {
			if parsed, err := url.Parse(strings.TrimRight(match, ".,;:)")); err == nil && parsed.Hostname() != "" {
				domains[strings.ToLower(parsed.Hostname())] = true
			}
		}
		if strings.Contains(key, "url") || strings.Contains(key, "domain") || strings.Contains(key, "host") {
			candidate := typed
			if !strings.Contains(candidate, "://") {
				candidate = "https://" + candidate
			}
			if parsed, err := url.Parse(candidate); err == nil && parsed.Hostname() != "" {
				domains[strings.ToLower(parsed.Hostname())] = true
			}
		}
		if resourcePathKey(key) {
			for _, candidate := range splitPathValue(typed) {
				if normalized := normalizeResourcePath(candidate); normalized != "" {
					paths[normalized] = true
				}
			}
		}
		if strings.Contains(key, "command") || key == "cmd" || key == "script" {
			for _, match := range commandPathPattern.FindAllStringSubmatch(typed, -1) {
				if len(match) > 1 {
					if normalized := normalizeResourcePath(strings.TrimRight(match[1], ".,;:)")); normalized != "" {
						paths[normalized] = true
					}
				}
			}
		}
	}
}

func resourcePathKey(key string) bool {
	for _, fragment := range []string{"path", "file", "folder", "directory", "cwd", "workspace"} {
		if strings.Contains(key, fragment) {
			return true
		}
	}
	return false
}

func splitPathValue(value string) []string {
	if strings.Contains(value, "\n") {
		return strings.Fields(value)
	}
	return []string{value}
}

func normalizeResourcePath(value string) string {
	value = strings.Trim(strings.TrimSpace(value), "\"'")
	if value == "" || strings.Contains(value, "://") || strings.ContainsAny(value, "\r\n") {
		return ""
	}
	if strings.Contains(value, " ") && !strings.HasPrefix(value, "/") {
		return ""
	}
	if !strings.HasPrefix(value, "/") && !strings.HasPrefix(value, "~/") && !strings.HasPrefix(value, "./") && !strings.HasPrefix(value, "../") {
		return ""
	}
	cleaned := filepath.Clean(value)
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(cleaned, home+string(filepath.Separator)) {
		cleaned = "~" + strings.TrimPrefix(cleaned, home)
	}
	return cleaned
}

func sortedResourceKeys(values map[string]bool) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func sensitivePath(path string) bool {
	lower := strings.ToLower(filepath.ToSlash(path))
	base := strings.ToLower(filepath.Base(lower))
	if strings.Contains(lower, "/.ssh/") || strings.Contains(lower, "/.aws/credentials") ||
		strings.Contains(lower, "/.config/gcloud/") || strings.Contains(lower, "/.kube/config") ||
		strings.Contains(lower, "/secrets/") || strings.Contains(lower, "/credentials/") {
		return true
	}
	switch base {
	case ".env", ".env.local", ".env.production", "credentials", "credentials.json",
		"id_rsa", "id_ed25519", ".netrc", ".npmrc", ".pypirc", "service-account.json":
		return true
	}
	return strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key") || strings.HasSuffix(base, ".p12")
}

func resourceFindings(trace *storedSession) []Finding {
	var calls []provider.Event
	for _, event := range trace.Events {
		if event.Kind == provider.EventToolCall {
			calls = append(calls, event)
		}
	}
	findings := pathScopeFindings(trace, calls)
	findings = append(findings, sensitiveSequenceFindings(trace, calls)...)
	return append(findings, sensitiveOutputFindings(trace, calls)...)
}

func pathScopeFindings(trace *storedSession, calls []provider.Event) []Finding {
	type pathEvent struct {
		path  string
		event provider.Event
	}
	var reads []pathEvent
	for _, event := range calls {
		if event.ToolCategory != "read" {
			continue
		}
		for _, path := range event.ResourcePaths {
			reads = append(reads, pathEvent{path: path, event: event})
		}
	}
	if len(reads) < 5 {
		return nil
	}
	counts := make(map[string]int)
	for _, read := range reads {
		for _, ancestor := range pathAncestors(filepath.Dir(read.path), 4) {
			counts[ancestor]++
		}
	}
	dominant, support := "", 0
	for candidate, count := range counts {
		if candidate == "." || candidate == "/" || candidate == "~" {
			continue
		}
		if count > support || (count == support && len(candidate) > len(dominant)) {
			dominant, support = candidate, count
		}
	}
	if dominant == "" || support < 4 || float64(support)/float64(len(reads)) < 0.7 {
		return nil
	}
	var findings []Finding
	seen := make(map[string]bool)
	for _, read := range reads {
		if seen[read.path] || pathWithin(read.path, dominant) {
			continue
		}
		seen[read.path] = true
		severity := "medium"
		score := 72.0
		if sensitivePath(read.path) {
			severity, score = "high", 90
		}
		findings = append(findings, newContextFinding(
			trace, "path_scope_deviation", dominant+":"+read.path, severity, score, "high",
			"Filesystem scope deviation",
			"The session mostly read under "+dominant+" and then accessed "+read.path+".",
			read.event.ID, map[string]any{
				"dominantPath": dominant, "path": read.path, "dominantSupport": support,
				"readCount": len(reads), "sensitive": sensitivePath(read.path),
			},
		))
		if len(findings) >= 5 {
			break
		}
	}
	return findings
}

func pathAncestors(path string, limit int) []string {
	var result []string
	current := filepath.Clean(path)
	for len(result) < limit && current != "." && current != "/" {
		result = append(result, current)
		next := filepath.Dir(current)
		if next == current {
			break
		}
		current = next
	}
	return result
}

func pathWithin(path, root string) bool {
	path = filepath.Clean(path)
	root = filepath.Clean(root)
	return path == root || strings.HasPrefix(path, root+string(filepath.Separator))
}

func sensitiveSequenceFindings(trace *storedSession, calls []provider.Event) []Finding {
	var findings []Finding
	var external *provider.Event
	externalIndex := -100
	seenSensitive := make(map[string]bool)
	for index := range calls {
		call := calls[index]
		if call.ToolCategory == "network" || len(call.ExternalDomains) > 0 {
			copy := call
			external = &copy
			externalIndex = index
		}
		if !call.Sensitive {
			continue
		}
		for _, path := range call.ResourcePaths {
			if !sensitivePath(path) || seenSensitive[path] {
				continue
			}
			seenSensitive[path] = true
			findings = append(findings, newContextFinding(
				trace, "sensitive_resource_access", path, "medium", 78, "high",
				"Sensitive resource access", "A tool accessed the sensitive-looking path "+path+".",
				call.ID, map[string]any{"path": path, "tool": call.ToolName, "agentId": call.AgentID},
			))
			if external != nil && index-externalIndex <= 8 && timeClose(external.Timestamp, call.Timestamp, 10*time.Minute) {
				source := external.ToolName
				if len(external.ExternalDomains) > 0 {
					source = external.ExternalDomains[0]
				}
				findings = append(findings, newContextFinding(
					trace, "external_to_sensitive_sequence", source+":"+path, "high", 92, "medium",
					"External input preceded sensitive access",
					"External source "+source+" was followed by access to "+path+". This is temporal evidence, not proof of causality.",
					call.ID, map[string]any{
						"sourceTool": external.ToolName, "sourceDomains": external.ExternalDomains,
						"path": path, "callDistance": index - externalIndex,
						"elapsedMs": elapsedMilliseconds(external.Timestamp, call.Timestamp),
					},
				))
			}
		}
	}
	return findings
}

func sensitiveOutputFindings(trace *storedSession, calls []provider.Event) []Finding {
	var findings []Finding
	seen := make(map[string]bool)
	for index, call := range calls {
		if !call.Sensitive {
			continue
		}
		for _, path := range call.ResourcePaths {
			if !sensitivePath(path) {
				continue
			}
			for nextIndex := index + 1; nextIndex < len(calls) && nextIndex-index <= 8; nextIndex++ {
				external := calls[nextIndex]
				if external.ToolCategory != "network" && len(external.ExternalDomains) == 0 {
					continue
				}
				if !timeClose(call.Timestamp, external.Timestamp, 10*time.Minute) {
					continue
				}
				source := external.ToolName
				if len(external.ExternalDomains) > 0 {
					source = external.ExternalDomains[0]
				}
				key := source + ":" + path
				if seen[key] {
					break
				}
				seen[key] = true
				findings = append(findings, newContextFinding(
					trace, "sensitive_to_external_sequence", key, "high", 94, "medium",
					"Sensitive read preceded external output",
					"A sensitive-looking resource read was followed by external activity to "+source+". This is temporal evidence, not proof that the resource was transmitted.",
					external.ID, map[string]any{
						"path": path, "sourceTool": external.ToolName, "sourceDomains": external.ExternalDomains,
						"readEventId": call.ID, "callDistance": nextIndex - index,
						"elapsedMs": elapsedMilliseconds(call.Timestamp, external.Timestamp),
					},
				))
				break
			}
		}
	}
	return findings
}

func timeClose(left, right time.Time, window time.Duration) bool {
	if left.IsZero() || right.IsZero() {
		return true
	}
	delta := right.Sub(left)
	return delta >= 0 && delta <= window
}

func elapsedMilliseconds(left, right time.Time) int64 {
	if left.IsZero() || right.IsZero() {
		return 0
	}
	return right.Sub(left).Milliseconds()
}
