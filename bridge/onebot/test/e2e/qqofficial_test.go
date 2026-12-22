//go:build integration && !noqqofficial && !noonebot && !noirc

package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// Reuse the existing executable/Ergo driver; only QQ's REST and gateway are mocked.
func TestQQOfficialErgoBridge(t *testing.T) {
	t.Run("default", func(t *testing.T) { testQQOfficialErgoBridge(t, false) })
	t.Run("markdown", func(t *testing.T) { testQQOfficialErgoBridge(t, true) })
}

func testQQOfficialErgoBridge(t *testing.T, useMarkdown bool) {
	address := startErgo(t, "precis")
	irc := connectIRC(t, address)
	irc.send(t, "CAP LS 302\r\nCAP REQ :message-tags echo-message\r\nNICK probe\r\nUSER probe 0 * :official test\r\nCAP END\r\n")
	irc.wait(t, func(line string) bool { return strings.Contains(line, " 001 probe ") })
	irc.send(t, "JOIN #qq\r\n")
	irc.wait(t, func(line string) bool { return strings.Contains(line, " 366 probe #qq ") })
	server, connections, requests := newQQOfficialServer(t)
	dir := t.TempDir()
	mediaDirectory := filepath.Join(dir, "media")
	if err := os.Mkdir(mediaDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	media := httptest.NewServer(http.FileServer(http.Dir(mediaDirectory)))
	t.Cleanup(media.Close)
	path := filepath.Join(dir, "qqofficial.toml")
	markdownOption := ""
	if useMarkdown {
		markdownOption = "UseMarkdown=true\n"
	}
	writeFile(t, path, []byte(fmt.Sprintf(`[general]
MediaDownloadPath=%q
MediaServerDownload=%q
[qqofficial.qq]
%s
AppID="app"
AppSecret="secret"
APIURL=%q
TokenURL=%q
RemoteNickFormat="[{PROTOCOL}] <{NICK}> "
RenderedForwardCopies=2
EventDumpAllMessages=true
EventDumpDirectory=%q
[irc.local]
Server=%q
Nick="qq-bridge"
UseRelayMsg=true
ReverseMention=true
BotMentionTarget="probe"
MessageDelay=10
RemoteNickFormat="{NICK}/{PROTOCOL}"
[[gateway]]
name="official"
enable=true
[[gateway.inout]]
account="irc.local"
channel="#qq"
[[gateway.inout]]
account="qqofficial.qq"
channel="G1"
`, mediaDirectory, media.URL, markdownOption, server.URL, server.URL+"/token", filepath.Join(dir, "qq-events"), address)))
	process := start(t, dir, "official-matterbridge", requiredEnv(t, "E2E_RELAY"), "-debug", "-conf", path)
	client := receive(t, connections)
	t.Cleanup(func() { client.conn.Close() })
	irc.wait(t, func(line string) bool {
		return strings.Contains(line, ":qq-bridge!") && strings.Contains(line, " JOIN #qq")
	})
	waitLog(t, process.logPath, "QQ official gateway online", 1)
	irc.send(t, "MODE #qq +o qq-bridge\r\n")
	irc.wait(t, func(line string) bool { return strings.Contains(line, " MODE #qq +o qq-bridge") })
	// Explicit IDs must survive IRC parsing before any QQ identity is cached.
	irc.send(t, "PRIVMSG #qq :@{OPENID_UNSEEN} cold mention\r\n")
	body := receive(t, requests)
	if useMarkdown {
		md, ok := body["markdown"].(map[string]any)
		if !ok || body["msg_type"] != float64(2) || !strings.Contains(md["content"].(string), `<qqbot-at-user id="OPENID_UNSEEN" /> cold mention`) {
			t.Fatalf("explicit openid did not survive IRC forwarding: %+v", body)
		}
	} else if body["markdown"] != nil || body["msg_type"] != float64(0) || !strings.Contains(body["content"].(string), "@{OPENID_UNSEEN} cold mention") {
		t.Fatalf("default explicit mention did not remain plain text: %+v", body)
	}
	if body["msg_id"] != nil {
		t.Fatalf("cold explicit mention used an incoming context: %+v", body)
	}
	push := func(id string, seq int, content string, extra map[string]any) {
		body := map[string]any{"id": id, "group_openid": "G1", "content": content,
			"timestamp": time.Now().Format(time.RFC3339Nano), "author": map[string]any{"id": "U1", "username": "Alice", "member_nickname": "张三"},
			"message_scene": map[string]any{"ext": []string{"msg_idx=REFIDX_" + id}}}
		for key, value := range extra {
			body[key] = value
		}
		client.send(t, map[string]any{"op": 0, "s": seq, "t": "GROUP_MESSAGE_CREATE", "d": body})
	}
	push("M1", 2, "<@BOT> hi @Bob", map[string]any{"mentions": []map[string]any{{"id": "BOT", "is_you": true}}})
	got := replyIRCMessage(t, irc, "probe hi Bob")
	if got.Source.Name != "张三/qqofficial" {
		t.Fatalf("official group nickname not used by RELAYMSG: %s", got.String())
	}
	parent, _ := got.Tags.Get("msgid")
	irc.send(t, "PRIVMSG #qq :@"+got.Source.Name+" hello\r\n")
	body = receive(t, requests)
	if useMarkdown {
		markdown := body["markdown"].(map[string]any)["content"].(string)
		if !strings.Contains(markdown, `<qqbot-at-user id="U1" /> hello`) {
			t.Fatalf("RELAYMSG nickname did not become an official mention: %+v", body)
		}
	} else if body["markdown"] != nil || body["msg_type"] != float64(0) || !strings.Contains(body["content"].(string), "@张三 hello") {
		t.Fatalf("default mention did not remain plain text: %+v", body)
	}
	if body["msg_id"] != "M1" {
		t.Fatalf("passive reply lost: %+v", body)
	}
	irc.send(t, "@+draft/reply="+parent+" PRIVMSG #qq :IRC reply\r\n")
	body = receive(t, requests)
	if body["message_reference"].(map[string]any)["message_id"] != "REFIDX_M1" {
		t.Fatalf("IRC reply did not use official reference index: %+v", body)
	}
	// A duplicate dispatch can add another index for the same QQ message.
	push("M1", 3, "<@BOT> hi @Bob", map[string]any{"message_scene": map[string]any{"ext": []string{"msg_idx=REFIDX_M1_replayed"}}})
	push("M2", 4, "QQ reply", map[string]any{"message_type": 103, "message_scene": map[string]any{"ext": []string{"msg_idx=REFIDX_M2", "ref_msg_idx=REFIDX_M1_replayed"}}})
	assertIRCReply(t, replyIRCMessage(t, irc, "QQ reply"), parent)
	// A quote can use an unseen index and omit the parent's native mention.
	quoteText := "First diagnostic paragraph.\n\nSecond diagnostic paragraph."
	push("diagnostic-parent", 5, "<@U2> "+quoteText, map[string]any{"mentions": []map[string]any{{"id": "U2", "username": "Charlie"}}})
	replyIRCMessage(t, irc, "First diagnostic paragraph.")
	replyIRCMessage(t, irc, "Second diagnostic paragraph.")
	push("diagnostic-reply", 6, "diagnostic reply", map[string]any{
		"message_type":  103,
		"message_scene": map[string]any{"ext": []string{"msg_idx=REFIDX_diagnostic_reply", "ref_msg_idx=REFIDX_unseen_parent"}},
		"msg_elements":  []map[string]any{{"content": quoteText}},
	})
	quoteReply := replyIRCMessage(t, irc, "diagnostic reply")
	if _, native := quoteReply.Tags.Get("+draft/reply"); native || !strings.Contains(quoteReply.Last(), "[回复：") {
		t.Fatalf("unknown index must keep the quote fallback: %s", quoteReply.String())
	}
	waitLog(t, process.logPath, "QQ official reply reference lookup", 2)
	waitLog(t, process.logPath, `reply_reference_index="REFIDX_unseen_parent"`, 1)
	files, err := filepath.Glob(filepath.Join(dir, "qq-events", "qq-event-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	captured := make(map[string]bool)
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var event struct {
			Data struct{ ID string } `json:"d"`
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			t.Fatal(err)
		}
		captured[event.Data.ID] = true
	}
	if !captured["diagnostic-parent"] || !captured["diagnostic-reply"] {
		t.Fatalf("raw original/reply events missing: %+v", captured)
	}
	push("M3", 7, "", map[string]any{"message_type": 102, "msg_elements": []map[string]any{
		{"content": "first node", "author": map[string]string{"username": "First"},
			"attachments": []map[string]string{{"filename": "photo.png", "content_type": "image/png", "url": "https://example.org/photo.png?rkey=original&spec=0"}}},
		{"msg_elements": []map[string]any{{"content": "nested node", "author": map[string]string{"username": "Second"}}}},
	}})
	readTranscript := func() string {
		t.Helper()
		line := irc.wait(t, func(line string) bool {
			return strings.Contains(line, " PRIVMSG #qq ") && strings.Contains(line, media.URL+"/") && strings.Contains(line, "/qq_forward.md")
		})
		address := strings.TrimSpace(line[strings.Index(line, media.URL):])
		response, err := media.Client().Get(address)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("Markdown download failed: status=%d, error=%v", response.StatusCode, err)
		}
		return string(data)
	}
	transcript := readTranscript()
	if transcript != "# First\nfirst node\n![photo.png](https://example.org/photo.png?rkey=original&spec=0)\n\n# Second\nnested node\n" {
		t.Fatalf("official inline transcript lost: %s", transcript)
	}
	rendered := `[群聊的聊天记录]
=== 消息 1 ===
[消息内容] rendered first
[发送者] Rendered Author
[附件1] 类型:动图 文件名:animation.jpg 尺寸:240x240 大小:835.7KB URL:https://multimedia.nt.qq.com.cn/download?fileid=same&rkey=first&spec=0

=== 消息 2 ===
[消息内容] rendered second
[发送者] Other Author

=== 消息 3 ===
[消息内容] rendered first
[发送者] Rendered Author
[附件1] 类型:动图 文件名:animation.jpg 尺寸:240x240 大小:835.7KB URL:https://multimedia.nt.qq.com.cn/download?fileid=same&rkey=second&spec=0

=== 消息 4 ===
[消息内容] rendered second
[发送者] Other Author
`
	push("M4", 8, rendered, map[string]any{"message_type": 102})
	transcript = readTranscript()
	if transcript != "# Rendered Author\nrendered first\n![animation.jpg](https://multimedia.nt.qq.com.cn/download?fileid=same&rkey=first&spec=0)\n\n# Other Author\nrendered second\n" {
		t.Fatalf("rendered transcript leaked duplicates or lost attribution: %s", transcript)
	}
	// Replay a content-only event with three nested record levels and replies.
	nested, err := os.ReadFile("../../../qqofficial/testdata/nested-forward.json")
	if err != nil {
		t.Fatal(err)
	}
	var event map[string]any
	if err := json.Unmarshal(nested, &event); err != nil {
		t.Fatal(err)
	}
	event["s"] = 9
	client.send(t, event)
	transcript = readTranscript()
	want, err := os.ReadFile("../../../qqofficial/testdata/nested-forward.md")
	if err != nil {
		t.Fatal(err)
	}
	if transcript != string(want) {
		t.Fatalf("nested transcript lost hierarchy or content: %s", transcript)
	}
	t.Logf("PASS: UseMarkdown=%t, QQ official REST/gateway, Ergo RELAYMSG, mentions, bidirectional replies and Markdown transcript downloads", useMarkdown)
}

func newQQOfficialServer(t *testing.T) (*httptest.Server, <-chan *peer, <-chan map[string]any) {
	t.Helper()
	connections := make(chan *peer, 4)
	requests := make(chan map[string]any, 32)
	var count atomic.Int64
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" {
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			client := &peer{conn: conn}
			connections <- client
			client.write(map[string]any{"op": 10, "d": map[string]int{"heartbeat_interval": 1000}})
			for {
				var event map[string]any
				if conn.ReadJSON(&event) != nil {
					return
				}
				if event["op"] == float64(2) {
					client.write(map[string]any{"op": 0, "s": 1, "t": "READY", "d": map[string]string{"session_id": "session"}})
				} else if event["op"] == float64(1) {
					client.write(map[string]int{"op": 11})
				}
			}
		}
		var result any = map[string]any{}
		switch r.URL.Path {
		case "/token":
			result = map[string]any{"access_token": "token", "expires_in": "7200"}
		case "/gateway":
			result = map[string]string{"url": strings.Replace(server.URL, "http", "ws", 1) + "/ws"}
		case "/v2/groups/G1/messages":
			var body map[string]any
			if json.NewDecoder(r.Body).Decode(&body) != nil || r.Header.Get("Authorization") != "QQBot token" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			requests <- body
			id := fmt.Sprintf("OUT%d", count.Add(1))
			result = map[string]any{"id": id, "ext_info": map[string]string{"ref_idx": "REFIDX_" + id}}
		}
		json.NewEncoder(w).Encode(result)
	}))
	t.Cleanup(server.Close)
	return server, connections, requests
}
