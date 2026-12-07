package qqofficial

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
)

func TestEventSnapshotRedactionAndBounds(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "")
	b.Log.Logger.SetLevel(logrus.DebugLevel)
	dir := t.TempDir()
	b.SetString("EventDumpDirectory", dir)
	data, _ := json.Marshal(map[string]any{
		"id": "../../unsafe-id", "content": "[群聊的聊天记录]\nbody",
		"author":        map[string]any{"username": "Alice", "access_token": "credential-1"},
		"message_scene": map[string]any{"ext": []string{"auth_token=credential-2", "msg_idx=REFIDX_known"}},
		"msg_elements":  []any{map[string]any{"clientSecret": "credential-3", "content": "body"}},
	})
	for range 10 {
		b.snapshotEvent(payload{T: "GROUP_MESSAGE_CREATE", D: data})
	}
	files, _ := filepath.Glob(filepath.Join(dir, "qq-event-*.json"))
	if len(files) != 8 {
		t.Fatalf("unbounded snapshots: %d", len(files))
	}
	for _, path := range files {
		raw, _ := os.ReadFile(path)
		info, _ := os.Stat(path)
		if strings.Contains(string(raw), "credential-") || !strings.Contains(string(raw), "Alice") ||
			!strings.Contains(string(raw), "REFIDX_known") || info.Mode().Perm() != 0600 {
			t.Fatal("snapshot lost useful data or exposed authentication fields")
		}
	}
}
