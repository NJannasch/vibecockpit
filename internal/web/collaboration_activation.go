package web

import (
	"regexp"
	"strings"

	"vibecockpit/internal/chat"
)

var collaborationMentionPattern = regexp.MustCompile(`(?i)@([a-z0-9][a-z0-9_-]*)`)

// collaborationAgentTargets applies the activation contract at the chat
// boundary. A one-agent DM is implicit; group and channel messages require an
// explicit mention, reply target, or tool list.
func collaborationAgentTargets(c *chat.Chat, content, replyToID string, explicit []string) []string {
	if c == nil {
		return nil
	}
	allowed := make(map[string]string, len(c.AgentTools))
	for _, tool := range c.AgentTools {
		allowed[strings.ToLower(tool)] = tool
	}
	seen := make(map[string]struct{})
	var result []string
	add := func(tool string) {
		tool = strings.TrimSpace(tool)
		if tool == "" {
			return
		}
		canonical, ok := allowed[strings.ToLower(tool)]
		if !ok {
			return
		}
		tool = canonical
		if _, ok := seen[strings.ToLower(tool)]; ok {
			return
		}
		seen[strings.ToLower(tool)] = struct{}{}
		result = append(result, tool)
	}
	for _, tool := range explicit {
		add(tool)
	}
	if (c.Kind == "channel" || c.Kind == "group") && watcherEventEnabled(c.WatcherEvents, "message") {
		for _, tool := range c.Watchers {
			add(tool)
		}
	}
	for _, match := range collaborationMentionPattern.FindAllStringSubmatch(content, -1) {
		if len(match) == 2 {
			add(match[1])
		}
	}
	if replyToID != "" {
		for _, message := range c.Messages {
			if message.ID != replyToID || message.AuthorKind != "agent" {
				continue
			}
			tool := message.Tool
			if tool == "" {
				tool = strings.TrimPrefix(message.AuthorID, "agent:")
			}
			add(tool)
			break
		}
	}
	if c.Kind == "dm" && len(c.AgentTools) == 1 {
		add(c.AgentTools[0])
	}
	return result
}

func watcherEventEnabled(events []string, event string) bool {
	if len(events) == 0 {
		return true
	}
	event = strings.ToLower(strings.TrimSpace(event))
	for _, configured := range events {
		if strings.EqualFold(configured, event) {
			return true
		}
	}
	return false
}
