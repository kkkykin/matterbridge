package qqofficial

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/sirupsen/logrus"
)

// Called with b.mu held. Log protocol metadata without matching quoted text
// or exposing authentication fields from message_scene.ext.
func (b *Bridge) logReplyReference(message groupMessage, parent, lookup string) {
	if !b.Log.Logger.IsLevelEnabled(logrus.DebugLevel) {
		return
	}
	elements := make([]map[string]any, 0, len(message.Elements))
	for _, element := range message.Elements {
		elements = append(elements, map[string]any{
			"msg_idx": element.Index, "author_id": element.Author.id(), "message_type": element.Type,
			"content_bytes": len(element.Content), "attachments": len(element.Attachments), "nested_elements": len(element.Elements),
		})
	}
	b.Log.WithFields(logrus.Fields{
		"group_openid": message.Group, "message_id": message.ID, "message_type": message.Type,
		"message_reference_index": sceneValue(message, "msg_idx"), "reply_reference_index": sceneValue(message, "ref_msg_idx"),
		"parent_message_id": parent, "reference_lookup": lookup, "reply_elements": elements,
		"reference_cache_entries": b.refs.Len(), "message_cache_entries": b.records.Len(),
	}).Debug("QQ official reply reference lookup")
}

// Optional local snapshots help compare actual platform events with its schemas.
// Authentication fields are removed; file names never include platform IDs.
func (b *Bridge) snapshotEvent(event payload) {
	dir := b.GetString("EventDumpDirectory")
	if dir == "" || !b.Log.Logger.IsLevelEnabled(logrus.DebugLevel) {
		return
	}
	var data map[string]any
	if json.Unmarshal(event.D, &data) != nil {
		return
	}
	content, _ := data["content"].(string)
	allMessages := b.GetBool("EventDumpAllMessages")
	if !allMessages && !recordTitle.MatchString(strings.TrimSpace(content)) && len(dataArray(data["msg_elements"])) == 0 {
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		b.Log.WithError(err).Warn("QQ event snapshot directory unavailable")
		return
	}
	files, _ := filepath.Glob(filepath.Join(dir, "qq-event-*.json"))
	limit := 8
	if allMessages {
		limit = 64
	}
	if len(files) >= limit {
		return
	}
	raw, err := json.MarshalIndent(map[string]any{
		"op": event.Op, "s": event.S, "t": event.T, "id": event.ID, "d": redactEvent(data),
	}, "", "  ")
	if err != nil {
		return
	}
	file, err := os.CreateTemp(dir, "qq-event-*.json")
	if err != nil {
		return
	}
	_, err = file.Write(raw)
	file.Close()
	if err != nil {
		b.Log.WithError(err).Warn("QQ event snapshot write failed")
		return
	}
	b.Log.WithField("path", file.Name()).Debug("QQ event snapshot saved")
}

func dataArray(value any) []any {
	items, _ := value.([]any)
	return items
}

func redactEvent(value any) any {
	switch value := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(value))
		for key, item := range value {
			lower := strings.ToLower(key)
			if lower == "authorization" || lower == "cookie" || lower == "password" || lower == "secret" ||
				lower == "clientsecret" || lower == "appsecret" || lower == "token" ||
				strings.HasSuffix(lower, "_token") || strings.HasSuffix(lower, "_secret") {
				continue
			}
			result[key] = redactEvent(item)
		}
		return result
	case []any:
		result := make([]any, 0, len(value))
		for _, item := range value {
			if text, ok := item.(string); ok && strings.HasPrefix(text, "auth_token=") {
				continue
			}
			result = append(result, redactEvent(item))
		}
		return result
	default:
		return value
	}
}
