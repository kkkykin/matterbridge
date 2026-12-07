package qqofficial

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/sirupsen/logrus"
)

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
	if !strings.HasPrefix(content, "[群聊的聊天记录]") && len(dataArray(data["msg_elements"])) == 0 {
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		b.Log.WithError(err).Warn("QQ event snapshot directory unavailable")
		return
	}
	files, _ := filepath.Glob(filepath.Join(dir, "qq-event-*.json"))
	if len(files) >= 8 {
		return
	}
	raw, err := json.MarshalIndent(map[string]any{"event": event.T, "data": redactEvent(data)}, "", "  ")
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
