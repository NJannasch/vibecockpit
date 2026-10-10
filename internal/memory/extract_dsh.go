package memory

import (
	"context"

	"vibecockpit/internal/dshlog"
	"vibecockpit/internal/sanitize"
)

func extractDSHMessages(path string) ([]Message, error) {
	log, err := dshlog.Read(context.Background(), path)
	if err != nil {
		return nil, err
	}
	var messages []Message
	for _, m := range log.Messages() {
		if len(messages) >= MaxMessagesPerSession {
			break
		}
		text := m.Text
		if len(text) > MaxMessageBytes {
			text = text[:MaxMessageBytes]
		}
		messages = append(messages, Message{
			Idx: len(messages), Role: m.Role, Timestamp: m.Time, Content: sanitize.Text(text),
		})
	}
	return messages, nil
}
