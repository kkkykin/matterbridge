package qqofficial

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
)

type apiCall struct {
	Method, Path string
	Body         map[string]any
	Raw          []byte
}

type testSocket struct {
	mu   sync.Mutex
	conn *websocket.Conn
}

func (s *testSocket) write(value any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn.WriteJSON(value)
}

type mockQQ struct {
	server  *httptest.Server
	mu      sync.Mutex
	calls   []apiCall
	sockets []*testSocket
	hook    func(apiCall) (int, any)
	auth    chan map[string]any
	seq     atomic.Int64
	ids     atomic.Int64
	images  atomic.Int64
	dropACK atomic.Bool
}

func newMockQQ(t *testing.T) *mockQQ {
	t.Helper()
	q := &mockQQ{auth: make(chan map[string]any, 16)}
	q.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" {
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			socket := &testSocket{conn: conn}
			q.mu.Lock()
			q.sockets = append(q.sockets, socket)
			q.mu.Unlock()
			socket.write(map[string]any{"op": 10, "d": map[string]int{"heartbeat_interval": 50}})
			for {
				var event map[string]any
				if conn.ReadJSON(&event) != nil {
					return
				}
				switch int(event["op"].(float64)) {
				case 1:
					if !q.dropACK.Load() {
						socket.write(map[string]int{"op": 11})
					}
				case 2, 6:
					q.auth <- event
					typeName := "READY"
					if event["op"].(float64) == 6 {
						typeName = "RESUMED"
					}
					socket.write(map[string]any{"op": 0, "s": q.seq.Add(1), "t": typeName, "d": map[string]string{"session_id": "session"}})
				}
			}
		}
		raw, _ := io.ReadAll(r.Body)
		call := apiCall{Method: r.Method, Path: r.URL.Path, Raw: raw}
		if strings.Contains(r.Header.Get("Content-Type"), "application/json") {
			json.Unmarshal(raw, &call.Body)
		}
		q.mu.Lock()
		q.calls = append(q.calls, call)
		hook := q.hook
		q.mu.Unlock()
		if hook != nil {
			if status, result := hook(call); status != 0 {
				w.WriteHeader(status)
				json.NewEncoder(w).Encode(result)
				return
			}
		}
		var result any = map[string]any{}
		switch {
		case r.URL.Path == "/token":
			result = map[string]any{"access_token": "token", "expires_in": "7200"}
		case r.URL.Path == "/gateway":
			result = map[string]string{"url": strings.Replace(q.server.URL, "http", "ws", 1) + "/ws"}
		case strings.HasSuffix(r.URL.Path, "/messages"):
			id := fmt.Sprintf("OUT%d", q.ids.Add(1))
			result = map[string]any{"id": id, "ext_info": map[string]string{"ref_idx": "REFIDX_" + id}}
		case r.URL.Path == "/v2/media-images/prepare":
			id := fmt.Sprintf("image%d", q.images.Add(1))
			result = map[string]string{"upload_id": id, "presigned_url": q.server.URL + "/upload/" + id}
		case r.URL.Path == "/v2/media-images/complete":
			id := call.Body["upload_id"].(string)
			result = map[string]string{"image_id": id, "url": "qqbot-media://image/v1/" + id}
		case strings.HasSuffix(r.URL.Path, "/upload_prepare"):
			result = map[string]any{"upload_id": "chunks", "block_size": "5242880", "parts": []map[string]any{
				{"index": 1, "presigned_url": q.server.URL + "/upload/part1"}, {"index": 2, "presigned_url": q.server.URL + "/upload/part2"},
			}}
		case strings.HasSuffix(r.URL.Path, "/files"):
			result = map[string]string{"file_info": "uploaded-file"}
		}
		json.NewEncoder(w).Encode(result)
	}))
	t.Cleanup(func() {
		q.mu.Lock()
		for _, socket := range q.sockets {
			socket.conn.Close()
		}
		q.mu.Unlock()
		q.server.Close()
	})
	return q
}

func (q *mockQQ) setHook(hook func(apiCall) (int, any)) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.hook = hook
}

func (q *mockQQ) messages() []apiCall {
	q.mu.Lock()
	defer q.mu.Unlock()
	var calls []apiCall
	for _, call := range q.calls {
		if call.Method == "POST" && strings.HasSuffix(call.Path, "/messages") {
			calls = append(calls, call)
		}
	}
	return calls
}

func (q *mockQQ) push(t *testing.T, kind string, message groupMessage) {
	t.Helper()
	q.mu.Lock()
	socket := q.sockets[len(q.sockets)-1]
	q.mu.Unlock()
	if err := socket.write(map[string]any{"op": 0, "s": q.seq.Add(1), "t": kind, "d": message}); err != nil {
		t.Fatal(err)
	}
}

func newTestBridge(t *testing.T, q *mockQQ, options string, clients ...*http.Client) *Bridge {
	t.Helper()
	// Never let a developer's production environment redirect fixture traffic.
	for key, value := range map[string]string{
		"APPID": "app", "APPSECRET": "secret", "APIURL": q.server.URL,
		"TOKENURL": q.server.URL + "/token", "GATEWAYURL": "",
	} {
		t.Setenv("MATTERBRIDGE_QQOFFICIAL_QQ_"+key, value)
	}
	t.Setenv("MATTERBRIDGE_GENERAL_GATEWAYURL", "")
	t.Setenv("MATTERBRIDGE_QQOFFICIAL_QQ_USEMARKDOWN", "")
	log := logrus.New()
	log.SetOutput(io.Discard)
	text := fmt.Sprintf("[qqofficial.qq]\nAppID='app'\nAppSecret='secret'\nAPIURL='%s'\nTokenURL='%s/token'\n%s", q.server.URL, q.server.URL, options)
	cfg := config.NewConfigFromString(log, []byte(text))
	var httpClient *http.Client
	if len(clients) > 0 {
		httpClient = clients[0]
	}
	b := New(&bridge.Config{Bridge: &bridge.Bridge{Account: "qqofficial.qq", Protocol: "qqofficial", Config: cfg, HttpClient: httpClient,
		Log: log.WithField("test", true)}, Remote: make(chan config.Message, 32)}).(*Bridge)
	if err := b.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Disconnect() })
	for _, group := range []string{"G1", "G2"} {
		if err := b.JoinChannel(config.ChannelInfo{Name: group}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := b.gateway.waitReady(ctx); err != nil {
		t.Fatal(err)
	}
	return b
}

func testMessage(id, group, text string) groupMessage {
	m := groupMessage{ID: id, Group: group, Content: text, Timestamp: time.Now().Format(time.RFC3339Nano), Author: user{ID: "U1", Name: "Alice", Nick: "Group Alice"}}
	m.Scene.Ext = []string{"msg_idx=REFIDX_" + id}
	return m
}

func received(t *testing.T, b *Bridge) config.Message {
	t.Helper()
	select {
	case message := <-b.Remote:
		return message
	case <-time.After(3 * time.Second):
		t.Fatal("no incoming QQ message")
		return config.Message{}
	}
}

func TestGroupMessageReplyAndScope(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "")
	m := testMessage("M1", "G1", "hello")
	m.Timestamp = time.Now().Add(-30 * time.Minute).Format(time.RFC3339Nano)
	q.push(t, "GROUP_MESSAGE_CREATE", m)
	got := received(t, b)
	if got.Username != "Group Alice" || got.ID != "M1" || got.Protocol != "qqofficial" || got.Channel != "G1" {
		t.Fatalf("incorrect normalized message: %+v", got)
	}
	id, err := b.Send(config.Message{Channel: "G1", Text: "reply", Username: "[irc] Bob ", ParentID: "M1"})
	if err != nil || id == "" {
		t.Fatalf("send failed: %s %v", id, err)
	}
	call := q.messages()[0]
	if call.Body["msg_id"] != "M1" || call.Body["msg_seq"] != float64(1) || call.Body["message_reference"].(map[string]any)["message_id"] != "REFIDX_M1" {
		t.Fatalf("passive reply/reference lost: %+v", call.Body)
	}
	quote := testMessage("M2", "G1", "quoted")
	quote.Type = 103
	quote.Scene.Ext = append(quote.Scene.Ext, "ref_msg_idx=REFIDX_"+id)
	q.push(t, "GROUP_MESSAGE_CREATE", quote)
	got = received(t, b)
	if got.ParentID != id || got.Quote == nil || got.Quote.Text != "reply" {
		t.Fatalf("outgoing reference not restored: %+v", got)
	}
	if _, err := b.Send(config.Message{Channel: "G2", Text: "other group", ParentID: id}); err != nil {
		t.Fatal(err)
	}
	last := q.messages()[1].Body
	if last["msg_id"] != nil || last["message_reference"] != nil {
		t.Fatalf("foreign group context leaked: %+v", last)
	}
}

func TestMentionsLiteralTextAndRewrites(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "UseMarkdown=true")
	m := testMessage("M1", "G1", "<@BOT> hello <@U2> <@all>")
	m.Mentions = []user{{ID: "BOT", IsYou: true}, {ID: "U2", Name: "Bob", Nick: "Group Bob"}, {Scope: "all"}}
	q.push(t, "GROUP_MESSAGE_CREATE", m)
	got := received(t, b)
	if got.Text != "@机器人 hello @Group Bob @全体成员" || got.MentionParts[0].Kind != config.MentionBot {
		t.Fatalf("native mentions not decoded: %+v", got)
	}
	for _, message := range []config.Message{
		{Channel: "G1", Text: "@Group Bob hi @all https://host/@Group <qqbot-at-everyone />", Username: "@Group Bob "},
		{Channel: "G1", Text: "alias: hello", MentionParts: []config.MentionPart{{Text: "alias", Kind: config.MentionUser, UserID: "U2", Account: b.Account, Channel: "G1"}, {Text: ": hello", Kind: config.MentionText}}},
		{Channel: "G2", Text: "alias: hello", MentionParts: []config.MentionPart{{Text: "alias", Kind: config.MentionUser, UserID: "U2", Account: b.Account, Channel: "G1"}, {Text: ": hello", Kind: config.MentionText}}},
		{Channel: "G1", Text: "rewritten", MentionParts: []config.MentionPart{{Text: "alias", Kind: config.MentionUser, UserID: "U2", Account: b.Account, Channel: "G1"}}},
	} {
		if _, err := b.Send(message); err != nil {
			t.Fatal(err)
		}
	}
	calls := q.messages()
	first := calls[0].Body["markdown"].(map[string]any)["content"].(string)
	if strings.Count(first, `<qqbot-at-user id="U2" />`) != 1 || strings.Contains(first, "<qqbot-at-everyone") || !strings.HasPrefix(first, "@Group Bob ") {
		t.Fatalf("unwanted native tag conversion: %s", first)
	}
	if calls[1].Body["msg_type"] != float64(2) || calls[2].Body["msg_type"] != float64(0) || calls[3].Body["content"] != "rewritten" {
		t.Fatalf("scope/rewrite protection failed: %+v", calls)
	}
}

func TestReplyRefusalAndSequenceRetries(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "")
	for _, id := range []string{"M1", "M2"} {
		q.push(t, "GROUP_MESSAGE_CREATE", testMessage(id, "G1", "hello"))
		received(t, b)
	}
	q.setHook(func(call apiCall) (int, any) {
		if call.Body["msg_id"] != nil {
			return 400, map[string]int{"err_code": 40034128}
		}
		return 0, nil
	})
	if _, err := b.Send(config.Message{Channel: "G1", Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	calls := q.messages()
	if len(calls) != 3 || calls[0].Body["msg_id"] != "M2" || calls[1].Body["msg_id"] != "M1" || calls[2].Body["msg_id"] != nil {
		t.Fatalf("incorrect bounded passive fallback: %+v", calls)
	}
	q.push(t, "GROUP_MESSAGE_CREATE", testMessage("M3", "G1", "hello"))
	q.push(t, "GROUP_MESSAGE_CREATE", testMessage("M3", "G1", "hello"))
	received(t, b)
	var rejected atomic.Bool
	q.setHook(func(call apiCall) (int, any) {
		if strings.HasSuffix(call.Path, "/messages") && !rejected.Swap(true) {
			return 400, map[string]int{"err_code": 40054005}
		}
		return 0, nil
	})
	if _, err := b.Send(config.Message{Channel: "G1", Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	calls = q.messages()
	if calls[3].Body["msg_seq"] != float64(1) || calls[4].Body["msg_seq"] != float64(2) {
		t.Fatalf("duplicate reply reused sequence: %+v", calls[3:])
	}
}

func TestImagesAndFileUpload(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "UseMarkdown=true")
	var buffer bytes.Buffer
	png.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, 112, 88)))
	imageBytes, fileBytes := buffer.Bytes(), []byte("hello file")
	var jpegBuffer bytes.Buffer
	jpeg.Encode(&jpegBuffer, image.NewRGBA(image.Rect(0, 0, 320, 200)), nil)
	jpegBytes := jpegBuffer.Bytes()
	message := config.Message{Channel: "G1", Text: "photos", Username: "Bob ", Extra: map[string][]any{"file": {
		config.FileInfo{Name: "one.png", Data: &imageBytes}, config.FileInfo{Name: "two.jpg", Data: &jpegBytes},
		config.FileInfo{Name: "../notes.txt", Data: &fileBytes},
	}}}
	if _, err := b.Send(message); err != nil {
		t.Fatal(err)
	}
	calls := q.messages()
	if len(calls) != 2 || calls[0].Body["msg_type"] != float64(2) || calls[1].Body["msg_type"] != float64(7) {
		t.Fatalf("images/file not sent correctly: %+v", calls)
	}
	content := calls[0].Body["markdown"].(map[string]any)["content"].(string)
	if strings.Count(content, "qqbot-media://") != 2 || !strings.Contains(content, "photos") {
		t.Fatalf("multi-image composition lost: %s", content)
	}
	if !strings.Contains(content, "#112px #88px") || !strings.Contains(content, "#320px #200px") || calls[0].Body["markdown"].(map[string]any)["force_verify_image_resource"] != true {
		t.Fatalf("image dimensions or transfer verification lost: %s", content)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	deletions := 0
	for _, call := range q.calls {
		if call.Method == "DELETE" {
			deletions++
		}
		if strings.HasSuffix(call.Path, "/files") && (call.Body["file_name"] != "notes.txt" || call.Body["srv_send_msg"] != false) {
			t.Fatalf("unsafe file upload parameters: %+v", call.Body)
		}
	}
	if deletions != 2 {
		t.Fatalf("image quota not released: %d deletions", deletions)
	}
}

func TestChunkUploadAndOptionalGroupState(t *testing.T) {
	q := newMockQQ(t)
	q.setHook(func(call apiCall) (int, any) {
		if strings.HasSuffix(call.Path, "/bot_state") {
			return 403, map[string]int{"err_code": 11253}
		}
		return 0, nil
	})
	b := newTestBridge(t, q, "CheckGroupState=true")
	data := bytes.Repeat([]byte("x"), (5<<20)+1)
	if _, err := b.Send(config.Message{Channel: "G1", Text: "big file", Extra: map[string][]any{"file": {config.FileInfo{Name: "big.bin", Data: &data}}}}); err != nil {
		t.Fatal(err)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	parts, finished := 0, 0
	for _, call := range q.calls {
		if call.Method == "PUT" {
			parts++
		}
		if strings.HasSuffix(call.Path, "/upload_part_finish") {
			finished++
		}
	}
	if parts != 2 || finished != 2 {
		t.Fatalf("chunk upload incomplete: parts=%d finishes=%d", parts, finished)
	}
}

func TestTranscriptAndBotFiltering(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "")
	m := testMessage("M1", "G1", "")
	m.Type = 102
	m.Elements = []messageElement{{Author: user{Name: "Bob"}, Content: "first"}, {Elements: []messageElement{{Content: "second", Attachments: []attachment{{URL: "https://example.org/a.png", Type: "image/png"}}}}}}
	q.push(t, "GROUP_MESSAGE_CREATE", m)
	got := received(t, b)
	if len(got.Extra["file"]) != 1 || len(got.Extra[config.ExtraForward]) != 0 {
		t.Fatalf("nested transcript did not become a file: %+v", got)
	}
	file := got.Extra["file"][0].(config.FileInfo)
	if text := string(*file.Data); text != "# Bob\nfirst\n\n# 未知作者\nsecond\n![附件](https://example.org/a.png)\n" {
		t.Fatalf("nested transcript lost: %s", text)
	}
	m.ID, m.Author.Bot = "BOT-MESSAGE", true
	q.push(t, "GROUP_MESSAGE_CREATE", m)
	select {
	case extra := <-b.Remote:
		t.Fatalf("bot message forwarded: %+v", extra)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestGatewayResumeAndShutdown(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "")
	first := <-q.auth
	identify := first["d"].(map[string]any)
	if first["op"] != float64(2) || identify["token"] != "QQBot token" || identify["intents"] != float64(1<<25) {
		t.Fatalf("invalid Identify: %+v", first)
	}
	q.push(t, "GROUP_MESSAGE_CREATE", testMessage("M1", "G1", "hello"))
	received(t, b)
	q.mu.Lock()
	q.sockets[0].conn.Close()
	q.mu.Unlock()
	select {
	case event := <-q.auth:
		resume := event["d"].(map[string]any)
		if event["op"] != float64(6) || resume["session_id"] != "session" || resume["seq"] != float64(2) {
			t.Fatalf("session/sequence not resumed: %+v", event)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("gateway did not reconnect")
	}
	replayed := testMessage("M1", "G1", "hello")
	replayed.Scene.Ext = []string{"msg_idx=REFIDX_resumed"}
	q.push(t, "GROUP_MESSAGE_CREATE", replayed)
	after := testMessage("M2", "G1", "after resume")
	after.Type = 103
	after.Scene.Ext = append(after.Scene.Ext, "ref_msg_idx=REFIDX_resumed")
	q.push(t, "GROUP_MESSAGE_CREATE", after)
	if got := received(t, b); got.ID != "M2" || got.ParentID != "M1" || got.Quote == nil || got.Quote.Text != "hello" {
		t.Fatalf("resume replay was duplicated or lost its reference: %+v", got)
	}
	if err := b.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Send(config.Message{Channel: "G1", Text: "offline"}); err == nil {
		t.Fatal("send after shutdown reported success")
	}
}

func TestHeartbeatFailureAndFatalClose(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "")
	<-q.auth
	q.dropACK.Store(true)
	select {
	case <-q.auth:
	case <-time.After(3 * time.Second):
		t.Fatal("missing heartbeat ACK did not reconnect")
	}
	q.dropACK.Store(false)
	q.mu.Lock()
	socket := q.sockets[len(q.sockets)-1]
	q.mu.Unlock()
	socket.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4014, "intent denied"), time.Now().Add(time.Second))
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		b.gateway.mu.Lock()
		fatal := b.gateway.fatal
		b.gateway.mu.Unlock()
		if fatalClose(fatal) {
			if _, err := b.Send(config.Message{Channel: "G1", Text: "offline"}); !fatalClose(err) {
				t.Fatalf("fatal gateway state not reported: %v", err)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("fatal close did not stop reconnecting")
}

func TestConcurrentRepliesUseDistinctSequences(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "PassiveReplyLimit=50")
	q.push(t, "GROUP_MESSAGE_CREATE", testMessage("M1", "G1", "hello"))
	received(t, b)
	var workers sync.WaitGroup
	for range 20 {
		workers.Go(func() {
			if _, err := b.Send(config.Message{Channel: "G1", Text: "reply"}); err != nil {
				t.Error(err)
			}
		})
	}
	workers.Wait()
	sequences := make(map[float64]bool)
	for _, call := range q.messages() {
		seq, ok := call.Body["msg_seq"].(float64)
		if call.Body["msg_id"] != "M1" || !ok || sequences[seq] {
			t.Fatalf("duplicate or lost reply reservation: %+v", call.Body)
		}
		sequences[seq] = true
	}
	if len(sequences) != 20 {
		t.Fatalf("higher reply allowance not used: %d", len(sequences))
	}
}

func TestImageRejectionFallsBackWithoutRepeatedUploads(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "UseMarkdown=true")
	var buffer bytes.Buffer
	png.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, 1, 1)))
	data := buffer.Bytes()
	q.setHook(func(call apiCall) (int, any) {
		if call.Body["markdown"] != nil {
			return 400, map[string]int{"err_code": 40034004}
		}
		return 0, nil
	})
	if _, err := b.Send(config.Message{Channel: "G1", Text: "picture", Extra: map[string][]any{
		"file": {config.FileInfo{Name: "a.png", Data: &data, URL: "https://example.org/a.png"}}, "irc_media_filename": {false},
	}}); err != nil {
		t.Fatal(err)
	}
	calls := q.messages()
	if len(calls) != 2 || !strings.Contains(calls[1].Body["content"].(string), "https://example.org/a.png") || strings.Contains(calls[1].Body["content"].(string), "[文件") || q.images.Load() != 1 {
		t.Fatalf("image rejection did not use bounded link fallback: %+v", calls)
	}
}

func TestMalformedUploadAndTranscriptLimits(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "UseMarkdown=true")
	q.setHook(func(call apiCall) (int, any) {
		if strings.HasSuffix(call.Path, "/upload_prepare") {
			return 200, map[string]any{"upload_id": "bad", "block_size": 0}
		}
		return 0, nil
	})
	if _, err := uploadMedia(context.Background(), b.api, "G1", make([]byte, (5<<20)+1), "bad.bin", 4); err == nil {
		t.Fatal("invalid chunk plan accepted")
	}
	element := messageElement{Content: strings.Repeat("界", 50000)}
	forward := decodeTranscript("bounded", []messageElement{element, {Content: "tail"}})
	if len(forward.Nodes) != 2 || forward.Nodes[1].Text != "[聊天记录已截断]" {
		t.Fatalf("transcript limit not visible: nodes=%d", len(forward.Nodes))
	}
	q.push(t, "GROUP_MESSAGE_CREATE", testMessage("BOT", "G1", "hello"))
	received(t, b)
	_, _, native := b.renderBody(config.Message{Channel: "G1", Text: "@all", MentionParts: []config.MentionPart{
		{Text: "@all", Kind: config.MentionNative, UserID: "all", Account: b.Account, Channel: "G1"},
	}})
	if native {
		t.Fatal("everyone metadata bypassed AllowMention")
	}
	if _, err := b.Send(config.Message{Channel: "unjoined", Text: "no"}); err == nil {
		t.Fatal("unjoined channel accepted")
	}
	if _, err := b.Send(config.Message{Channel: "G1", Event: config.EventMsgDelete}); err != nil {
		t.Fatal(err)
	}
}

func TestOperationDeadlinesAndGatewayProxy(t *testing.T) {
	q := newMockQQ(t)
	var proxies atomic.Int32
	client := &http.Client{Timeout: time.Millisecond, Transport: &http.Transport{Proxy: func(*http.Request) (*url.URL, error) {
		proxies.Add(1)
		return nil, nil
	}}}
	q.setHook(func(call apiCall) (int, any) {
		if call.Path == "/token" {
			time.Sleep(20 * time.Millisecond)
		}
		return 0, nil
	})
	b := newTestBridge(t, q, "", client)
	// Two HTTP requests (token and gateway) and the WS handshake must use the
	// same proxy selection. Token fetching must outlive the shared 1ms timeout.
	if proxies.Load() < 3 {
		t.Fatalf("gateway ignored the configured HTTP proxy transport: %d", proxies.Load())
	}
	if _, err := b.Send(config.Message{Channel: "G1", Text: "hello"}); err != nil {
		t.Fatal(err)
	}
}
