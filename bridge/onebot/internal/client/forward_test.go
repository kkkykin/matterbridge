package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestForwardFormats(t *testing.T) {
	for _, raw := range []string{
		`{"message":[{"type":"node","data":{"user_id":"9007199254740993","nickname":"Alice","content":[{"type":"text","data":{"text":"hello"}}]}}]}`,
		`{"messages":[{"user_id":9007199254740993,"sender":{"nickname":"Alice"},"message":"hello"}]}`,
		`{"messages":[{"sender":{"user_id":9007199254740993,"nickname":"Alice"},"content":[{"type":"text","data":{"text":"hello"}}]}]}`,
		`{"messages":[{"sender":{"user_id":"9007199254740993","nickname":"Alice"},"content":"hello"}]}`,
		`{"messages":[{"user_id":0,"sender":{"user_id":9007199254740993,"nickname":"Alice"},"message":null,"content":"hello"}]}`,
		`{"messages":[{"user_id":9007199254740993,"sender":{"user_id":123,"nickname":"Bob","card":"Alice"},"message":"hello","content":"other body"}]}`,
	} {
		nodes, err := decodeForward(json.RawMessage(raw))
		if err != nil || len(nodes) != 1 {
			t.Fatalf("decode: %v, %v", nodes, err)
		}
		text, _, err := MessageText(nodes[0].Content)
		if err != nil || text != "hello" || nodes[0].UserID != 9007199254740993 || nodes[0].Nickname != "Alice" {
			t.Fatalf("node: %+v, %v", nodes[0], err)
		}
	}
	for _, raw := range []string{`{}`, `{"message":[]}`, `{"messages":null}`, `{"message":[{"type":"text","data":{}}]}`, `{"message":[{"type":"node","data":{"id":"42"}}]}`} {
		if _, err := decodeForward(json.RawMessage(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestForwardMessageParameters(t *testing.T) {
	const id = "long-forward-resource-id"
	for _, tc := range []struct {
		name, key, data string
	}{
		{"onebot", "id", `{"message":[{"type":"node","data":{"user_id":"123","nickname":"Alice","content":"hello"}}]}`},
		{"llbot", "message_id", `{"messages":[{"sender":{"user_id":123,"nickname":"Alice"},"content":[{"type":"text","data":{"text":"hello"}}]}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close()
				for {
					var req struct {
						Action, Echo string
						Params       map[string]string
					}
					if conn.ReadJSON(&req) != nil {
						return
					}
					if req.Action != "get_forward_msg" || req.Params[tc.key] != id {
						t.Errorf("unexpected forward request: %+v", req)
						_ = conn.WriteJSON(map[string]any{"status": "failed", "retcode": 1400, "echo": req.Echo})
						continue
					}
					_ = conn.WriteJSON(map[string]any{"status": "ok", "retcode": 0, "echo": req.Echo, "data": json.RawMessage(tc.data)})
				}
			}))
			defer server.Close()
			c := New("ws"+strings.TrimPrefix(server.URL, "http"), "", testLogger())
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			done := make(chan struct{})
			go func() { defer close(done); c.Run(ctx) }()
			defer func() { cancel(); <-done }()
			nodes, err := c.ForwardMessage(ctx, id)
			if err != nil || len(nodes) != 1 {
				t.Fatalf("forward lookup: %+v, %v", nodes, err)
			}
			text, _, err := MessageText(nodes[0].Content)
			if err != nil || text != "hello" || nodes[0].UserID != 123 || nodes[0].Nickname != "Alice" {
				t.Fatalf("forward node: %+v, %v", nodes[0], err)
			}
		})
	}
}

func TestNativeForwardRefs(t *testing.T) {
	for _, raw := range []string{
		`"&#91;CQ:forward,id=literal&#93;[CQ:forward,id=a&amp;b]"`,
		`[{"type":"text","data":{"text":"[CQ:forward,id=literal]"}},{"type":"forward","data":{"id":"a&b"}}]`,
	} {
		if refs := ForwardRefs(json.RawMessage(raw)); !reflect.DeepEqual(refs, []ForwardRef{{ID: "a&b"}}) {
			t.Fatal(refs)
		}
	}
}

func TestInlineForwardRefs(t *testing.T) {
	raw := json.RawMessage(`[{"type":"forward","data":{"id":"not-fetchable","content":[{"sender":{"nickname":"Alice"},"message":"inner body"}]}},{"type":"node","data":{"user_id":"123","nickname":"Bob","content":"standard body"}},{"type":"forward","data":{"id":"llbot-inline","content":[{"sender":{"user_id":"456","nickname":"Carol"},"content":[{"type":"text","data":{"text":"llbot body"}},{"type":"forward","data":{"id":"nested","content":[{"sender":{"user_id":789,"nickname":"Dave"},"content":"nested body"}]}}]}]}}]`)
	refs := ForwardRefs(raw)
	if len(refs) != 3 || refs[0].ID != "not-fetchable" {
		t.Fatal("lost inline forward")
	}
	for i, want := range []string{"inner body", "standard body", "llbot body[合并转发]"} {
		nodes, err := InlineForward(refs[i].Content)
		if err != nil || len(nodes) != 1 {
			t.Fatalf("inline decode: %v", err)
		}
		text, _, err := MessageText(nodes[0].Content)
		if err != nil || text != want {
			t.Fatalf("inline text: %q %v", text, err)
		}
	}
	nodes, _ := InlineForward(refs[2].Content)
	if nodes[0].UserID != 456 || nodes[0].Nickname != "Carol" {
		t.Fatalf("lost LLBot inline sender: %+v", nodes[0])
	}
	nested := ForwardRefs(nodes[0].Content)
	if len(nested) != 1 || nested[0].ID != "nested" {
		t.Fatalf("lost LLBot nested forward: %+v", nested)
	}
	nodes, err := InlineForward(nested[0].Content)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("nested decode: %v", err)
	}
	text, _, err := MessageText(nodes[0].Content)
	if err != nil || text != "nested body" || nodes[0].UserID != 789 || nodes[0].Nickname != "Dave" {
		t.Fatalf("nested node: %+v, %v", nodes[0], err)
	}
}
