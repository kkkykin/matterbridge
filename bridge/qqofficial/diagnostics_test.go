package qqofficial

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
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

func TestNamedTranscriptSnapshotWithoutElements(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "")
	b.Log.Logger.SetLevel(logrus.DebugLevel)
	dir := t.TempDir()
	b.SetString("EventDumpDirectory", dir)
	content := "\r\n [示例用户的聊天记录]\r\n=== 消息 1 ===\r\n[消息内容] hello"
	data, err := json.Marshal(map[string]any{"content": content, "message_type": 102})
	if err != nil {
		t.Fatal(err)
	}
	b.snapshotEvent(payload{T: "GROUP_MESSAGE_CREATE", D: data})
	files, err := filepath.Glob(filepath.Join(dir, "qq-event-*.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("named transcript without msg_elements was not captured: files=%d err=%v", len(files), err)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var captured struct {
		Data struct {
			Content string `json:"content"`
		} `json:"d"`
	}
	if json.Unmarshal(raw, &captured) != nil || captured.Data.Content != content {
		t.Fatalf("snapshot lost the original named transcript: %s", raw)
	}
}

func TestAllMessageSnapshotsPreserveOriginalEvents(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "")
	b.Log.Logger.SetLevel(logrus.DebugLevel)
	dir := t.TempDir()
	b.SetString("EventDumpDirectory", dir)
	b.SetBool("EventDumpAllMessages", true)
	sequence := int64(42)
	data, err := json.Marshal(map[string]any{
		"id": "M1", "group_openid": "G1", "content": "ordinary original", "message_type": 0,
		"author":          map[string]any{"id": "U1", "username": "Alice"},
		"message_scene":   map[string]any{"ext": []string{"msg_idx=REFIDX_first", "msg_idx=REFIDX_second", "auth_token=credential"}},
		"server_metadata": map[string]any{"sequence": 17},
	})
	if err != nil {
		t.Fatal(err)
	}
	event := payload{Op: 0, T: "GROUP_MESSAGE_CREATE", ID: "EVENT1", S: &sequence, D: data}
	if _, ok := b.incoming(event); !ok {
		t.Fatal("ordinary original message was dropped")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "qq-event-*.json"))
	if len(files) != 1 {
		t.Fatalf("ordinary original event was not captured: %d", len(files))
	}
	raw, _ := os.ReadFile(files[0])
	var captured map[string]any
	if json.Unmarshal(raw, &captured) != nil || strings.Contains(string(raw), "credential") || captured["s"] != float64(sequence) || captured["id"] != event.ID || captured["t"] != event.T {
		t.Fatalf("snapshot lost its envelope or exposed authentication data: %s", raw)
	}
	body, ok := captured["d"].(map[string]any)
	if !ok || body["content"] != "ordinary original" || body["server_metadata"] == nil || !strings.Contains(string(raw), "REFIDX_first") || !strings.Contains(string(raw), "REFIDX_second") {
		t.Fatalf("snapshot discarded unparsed fields or duplicate indexes: %s", raw)
	}
	unknown := testMessage("other", "G3", "unconfigured group")
	b.incoming(replyTestEvent(t, unknown))
	files, _ = filepath.Glob(filepath.Join(dir, "qq-event-*.json"))
	if len(files) != 1 {
		t.Fatal("unconfigured group was captured")
	}
	// Duplicate dispatches must also be captured before deduplication.
	for range 70 {
		if _, ok := b.incoming(event); ok {
			t.Fatal("snapshotting caused a duplicate relay")
		}
	}
	files, _ = filepath.Glob(filepath.Join(dir, "qq-event-*.json"))
	if len(files) != 64 {
		t.Fatalf("full-event snapshots are unbounded: %d", len(files))
	}
}

func TestReplyDiagnosticsKeepsUnknownIndexUnresolved(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "")
	b.Log.Logger.SetLevel(logrus.DebugLevel)
	hook := logtest.NewLocal(b.Log.Logger)
	original := testMessage("M1", "G1", "original text")
	b.incoming(replyTestEvent(t, original))
	for _, index := range []string{"", "REFIDX_M1"} {
		reply := testMessage("reply-"+index, "G1", "reply")
		reply.Type = 103
		reply.Scene.Ext = append(reply.Scene.Ext, "ref_msg_idx=REFIDX_unseen", "auth_token=credential")
		reply.Elements = []messageElement{{Index: index, Content: original.Content, Author: original.Author}}
		got, ok := b.incoming(replyTestEvent(t, reply))
		if !ok || got.ParentID != "REFIDX_unseen" || got.Quote == nil || got.Quote.Text != original.Content {
			t.Fatalf("diagnostic build must preserve the unknown-index fallback: %+v", got)
		}
	}
	lookups, originals := 0, 0
	for _, entry := range hook.AllEntries() {
		raw, err := json.Marshal(entry.Data)
		if err != nil || strings.Contains(string(raw), "credential") {
			t.Fatalf("diagnostics exposed authentication data: %s", raw)
		}
		if entry.Message == "QQ official incoming message indexed" && entry.Data["message_id"] == "M1" {
			originals++
			if entry.Data["group_openid"] != "G1" || entry.Data["message_reference_index"] != "REFIDX_M1" {
				t.Fatalf("original message index missing: %+v", entry.Data)
			}
		}
		if entry.Message != "QQ official reply reference lookup" {
			continue
		}
		lookups++
		if entry.Data["reference_lookup"] != "missing" || entry.Data["reply_reference_index"] != "REFIDX_unseen" || entry.Data["parent_message_id"] != "REFIDX_unseen" {
			t.Fatalf("reply lookup metadata missing: %+v", entry.Data)
		}
		elements, ok := entry.Data["reply_elements"].([]map[string]any)
		if !ok || len(elements) != 1 || elements[0]["author_id"] != original.Author.id() || elements[0]["content_bytes"] != len(original.Content) || elements[0]["msg_idx"] == nil {
			t.Fatalf("quoted element metadata missing: %+v", entry.Data)
		}
	}
	if lookups != 2 || originals != 1 {
		t.Fatalf("missing diagnostic entries: lookups=%d originals=%d", lookups, originals)
	}
}
