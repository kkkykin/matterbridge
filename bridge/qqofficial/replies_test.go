package qqofficial

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
)

func replyTestEvent(t *testing.T, message groupMessage) payload {
	t.Helper()
	data, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	return payload{T: "GROUP_MESSAGE_CREATE", D: data}
}

func TestDuplicateMessageLearnsReferenceIndexes(t *testing.T) {
	for _, originalRef := range []string{"REFIDX_original", ""} {
		t.Run(originalRef, func(t *testing.T) {
			q := newMockQQ(t)
			b := newTestBridge(t, q, "")
			original := testMessage("M1", "G1", "original")
			original.Scene.Ext = []string{"msg_idx=" + originalRef}
			if _, ok := b.incoming(replyTestEvent(t, original)); !ok {
				t.Fatal("original message was dropped")
			}

			duplicate := original
			duplicate.Scene.Ext = []string{"msg_idx=REFIDX_updated"}
			if _, ok := b.incoming(replyTestEvent(t, duplicate)); ok {
				t.Fatal("duplicate message was forwarded twice")
			}
			reply := testMessage("M2", "G1", "reply")
			reply.Type = 103
			reply.Scene.Ext = append(reply.Scene.Ext, "ref_msg_idx=REFIDX_updated")
			got, ok := b.incoming(replyTestEvent(t, reply))
			if !ok || got.ParentID != original.ID || got.Quote == nil || got.Quote.Text != original.Content {
				t.Fatalf("reply did not resolve the duplicate's index: %+v", got)
			}
			if ref := b.reference("G1", original.ID); ref != "REFIDX_updated" {
				t.Fatalf("outgoing reply uses stale index %q", ref)
			}

			// A replay without an index must not erase the one already learned.
			duplicate.Scene.Ext = nil
			b.incoming(replyTestEvent(t, duplicate))
			if ref := b.reference("G1", original.ID); ref != "REFIDX_updated" {
				t.Fatalf("index-less duplicate erased reference %q", ref)
			}
			if originalRef != "" {
				reply.ID = "M3"
				reply.Scene.Ext = []string{"ref_msg_idx=" + originalRef}
				got, ok = b.incoming(replyTestEvent(t, reply))
				if !ok || got.ParentID != original.ID {
					t.Fatalf("original index alias was lost: %+v", got)
				}
			}
		})
	}
}

func TestReplyRecoversEvictedIndexFromRetainedRecord(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "")
	// Equal capacities still allow these LRUs to evict different messages.
	b.records.Resize(2)
	b.refs.Resize(2)
	for _, id := range []string{"M1", "M2"} {
		b.incoming(replyTestEvent(t, testMessage(id, "G1", "original "+id)))
	}
	if ref := b.reference("G1", "M1"); ref != "REFIDX_M1" {
		t.Fatalf("parent was not retained: %q", ref)
	}
	b.incoming(replyTestEvent(t, testMessage("M3", "G1", "newest")))
	if b.refs.Contains(messageKey{"G1", "REFIDX_M1"}) || !b.records.Contains(messageKey{"G1", "M1"}) {
		t.Fatal("test did not evict the index while retaining its message")
	}

	reply := testMessage("M4", "G1", "reply")
	reply.Type = 103
	reply.Scene.Ext = append(reply.Scene.Ext, "ref_msg_idx=REFIDX_M1")
	got, ok := b.incoming(replyTestEvent(t, reply))
	if !ok || got.ParentID != "M1" || got.Quote == nil || got.Quote.Text != "original M1" {
		t.Fatalf("retained parent lost its native reply: %+v", got)
	}
	// An index from a different group must remain unresolved.
	reply.ID, reply.Group = "M5", "G2"
	got, ok = b.incoming(replyTestEvent(t, reply))
	if !ok || got.ParentID != "REFIDX_M1" || got.Quote == nil || got.Quote.Text != "" {
		t.Fatalf("reply lookup crossed groups: %+v", got)
	}
}

func TestOutgoingEchoLearnsReferenceWithoutRelaying(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "")
	id, err := b.Send(config.Message{Channel: "G1", Username: "Bob ", Text: "outgoing"})
	if err != nil {
		t.Fatal(err)
	}
	echo := testMessage(id, "G1", "outgoing")
	echo.Author.Bot = true
	echo.Scene.Ext = []string{"msg_idx=REFIDX_echo"}
	if _, ok := b.incoming(replyTestEvent(t, echo)); ok {
		t.Fatal("outgoing echo was relayed")
	}
	if ref := b.reference("G1", id); ref != "REFIDX_echo" {
		t.Fatalf("outgoing echo did not update its index: %q", ref)
	}
	for _, ref := range []string{"REFIDX_echo", "REFIDX_" + id} {
		reply := testMessage("reply-"+ref, "G1", "reply")
		reply.Type = 103
		reply.Scene.Ext = append(reply.Scene.Ext, "ref_msg_idx="+ref)
		got, ok := b.incoming(replyTestEvent(t, reply))
		if !ok || got.ParentID != id || got.Quote == nil || got.Quote.Text != "outgoing" {
			t.Fatalf("reply did not resolve outgoing index %q: %+v", ref, got)
		}
	}
}

func TestDuplicateLearnsReferenceAfterRecordEviction(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "")
	original := testMessage("M1", "G1", "original")
	b.incoming(replyTestEvent(t, original))
	b.records.Remove(messageKey{"G1", original.ID})
	b.refs.Remove(messageKey{"G1", "REFIDX_M1"})
	original.Scene.Ext = []string{"msg_idx=REFIDX_replayed"}
	if _, ok := b.incoming(replyTestEvent(t, original)); ok {
		t.Fatal("record eviction caused a duplicate relay")
	}
	reply := testMessage("M2", "G1", "reply")
	reply.Type = 103
	reply.Scene.Ext = append(reply.Scene.Ext, "ref_msg_idx=REFIDX_replayed")
	got, ok := b.incoming(replyTestEvent(t, reply))
	if !ok || got.ParentID != original.ID {
		t.Fatalf("replayed index did not recover the message ID: %+v", got)
	}
}

func TestOutgoingEchoBeforeReceiptLearnsReference(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "")
	echo := testMessage("OUT1", "G1", "outgoing")
	echo.Author.Bot = true
	echo.Scene.Ext = []string{"msg_idx=REFIDX_early_echo"}
	echoEvent := replyTestEvent(t, echo)
	relayed := make(chan bool, 1)
	q.setHook(func(call apiCall) (int, any) {
		if call.Method != http.MethodPost || !strings.HasSuffix(call.Path, "/messages") {
			return 0, nil
		}
		// The gateway event can be processed before the REST response supplies
		// the outgoing message ID and its reference index.
		_, ok := b.incoming(echoEvent)
		relayed <- ok
		return http.StatusOK, map[string]any{"id": "OUT1", "ext_info": map[string]string{"ref_idx": "REFIDX_receipt"}}
	})
	id, err := b.Send(config.Message{Channel: "G1", Text: "outgoing"})
	if err != nil {
		t.Fatal(err)
	}
	if <-relayed {
		t.Fatal("early outgoing echo was relayed")
	}
	reply := testMessage("M2", "G1", "reply")
	reply.Type = 103
	reply.Scene.Ext = append(reply.Scene.Ext, "ref_msg_idx=REFIDX_early_echo")
	got, ok := b.incoming(replyTestEvent(t, reply))
	if !ok || got.ParentID != id || got.Quote == nil || got.Quote.Text != "outgoing" {
		t.Fatalf("early echo lost its reference alias: %+v", got)
	}
}
