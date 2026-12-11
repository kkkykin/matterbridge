//go:build integration && !noqqofficial && !noonebot && !noirc

package e2e

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestQQOfficialMultiline(t *testing.T) {
	for _, useMarkdown := range []bool{false, true} {
		for _, scenario := range []struct {
			name               string
			split, relay       bool
			maxBytes, maxLines int
			messageLength      int
		}{
			{"split", true, false, 4096, 16, 0},
			{"no_split", false, false, 4096, 16, 0},
			{"small_limits", true, false, 256, 4, 0},
			{"long_configured_lines", false, false, 4096, 16, 1024},
			{"relaymsg", true, true, 4096, 16, 0},
		} {
			t.Run(fmt.Sprintf("markdown=%t/%s", useMarkdown, scenario.name), func(t *testing.T) {
				address := startErgo(t, "precis", func(cfg map[string]any) {
					limits := cfg["limits"].(map[string]any)["multiline"].(map[string]any)
					limits["max-bytes"], limits["max-lines"] = scenario.maxBytes, scenario.maxLines
				})
				irc := connectIRC(t, address)
				irc.send(t, "CAP LS 302\r\nCAP REQ :batch message-tags echo-message draft/multiline\r\nNICK probe\r\nUSER probe 0 * :official multiline test\r\nCAP END\r\n")
				irc.wait(t, func(line string) bool { return strings.Contains(line, " 001 probe ") })
				irc.send(t, "JOIN #qq\r\n")
				irc.wait(t, func(line string) bool { return strings.Contains(line, " 366 probe #qq ") })
				server, connections, requests := newQQOfficialServer(t)
				dir := t.TempDir()
				path := filepath.Join(dir, "qqofficial-multiline.toml")
				nickFormat := "[{PROTOCOL}] <{NICK}> "
				if scenario.relay {
					nickFormat = "{NICK}/{PROTOCOL}"
				}
				writeFile(t, path, []byte(fmt.Sprintf(`[qqofficial.qq]
AppID="app"
AppSecret="secret"
APIURL=%q
TokenURL=%q
UseMarkdown=%t
RemoteNickFormat="[{PROTOCOL}] <{NICK}> "
[irc.local]
Server=%q
Nick="qq-bridge"
Charset="utf-8"
MessageDelay=10
MessageSplit=%t
MessageLength=%d
UseRelayMsg=%t
RemoteNickFormat=%q
[[gateway]]
name="official-multiline"
enable=true
[[gateway.inout]]
account="irc.local"
channel="#qq"
[[gateway.inout]]
account="qqofficial.qq"
channel="G1"
`, server.URL, server.URL+"/token", useMarkdown, address, scenario.split, scenario.messageLength, scenario.relay, nickFormat)))
				process := start(t, dir, "official-multiline-matterbridge", requiredEnv(t, "E2E_RELAY"), "-debug", "-conf", path)
				client := receive(t, connections)
				t.Cleanup(func() { client.conn.Close() })
				irc.wait(t, func(line string) bool {
					return strings.Contains(line, ":qq-bridge!") && strings.Contains(line, " JOIN #qq")
				})
				waitLog(t, process.logPath, "QQ official gateway online", 1)
				if scenario.relay {
					irc.send(t, "MODE #qq +o qq-bridge\r\n")
					irc.wait(t, func(line string) bool { return strings.Contains(line, " MODE #qq +o qq-bridge") })
				}

				// The native mention exercises Markdown rendering as well as the
				// default text path. Batch colors are removed; newlines stay intact.
				irc.send(t, "BATCH +incoming draft/multiline #qq\r\n@batch=incoming PRIVMSG #qq :\x0304第一行\x0f\r\n@batch=incoming PRIVMSG #qq :\r\n@batch=incoming PRIVMSG #qq :@{OPENID_UNSEEN} 第三行\r\n@batch=incoming;draft/multiline-concat PRIVMSG #qq :续接  \r\nBATCH -incoming\r\n")
				incoming, text, parts := readMultiline(t, irc)
				incomingID, _ := incoming.Tags.Get("msgid")
				if incomingID == "" || parts != 4 || text != "\x0304第一行\x0f\n\n@{OPENID_UNSEEN} 第三行续接  " {
					t.Fatalf("bad IRC batch: id=%q, parts=%d, text=%q", incomingID, parts, text)
				}
				request := receive(t, requests)
				want := "[irc] <probe> 第一行\n\n@{OPENID_UNSEEN} 第三行续接  "
				if useMarkdown {
					want = "\\[irc\\] &lt;probe&gt; \n第一行\n\n<qqbot-at-user id=\"OPENID_UNSEEN\" /> 第三行续接  "
				}
				assertQQOfficialMultilineContent(t, request, want, useMarkdown)
				if request["msg_id"] != nil {
					t.Fatalf("cold multiline incorrectly acquired QQ context: %+v", request)
				}
				// The REST response must be cached before emitting its native reply.
				waitLog(t, process.logPath, "mID qqofficial.qq: OUT1", 1)
				push := func(id string, sequence int, content, parent string) {
					ext := []string{"msg_idx=REFIDX_" + id}
					body := map[string]any{"id": id, "group_openid": "G1", "content": content,
						"timestamp": time.Now().Format(time.RFC3339Nano),
						"author":    map[string]string{"id": "U1", "username": "Alice", "member_nickname": "张三"}}
					if parent != "" {
						ext = append(ext, "ref_msg_idx="+parent)
						body["message_type"] = 103
					}
					body["message_scene"] = map[string]any{"ext": ext}
					client.send(t, map[string]any{"op": 0, "s": sequence, "t": "GROUP_MESSAGE_CREATE", "d": body})
				}
				push("QQ_REPLY", 2, "回复第一行\n\n回复第三行", "REFIDX_OUT1")
				if scenario.relay {
					for _, line := range []string{"回复第一行", "回复第三行"} {
						got := replyIRCMessage(t, irc, line)
						assertIRCReply(t, got, incomingID)
						if got.Source.Name != "张三/qqofficial" {
							t.Fatalf("RELAYMSG lost official sender: %s", got.String())
						}
					}
					assertQQOfficialQuiet(t, irc, requests)
					return
				}
				reply, replyText, _ := readMultiline(t, irc)
				assertIRCReply(t, reply, incomingID)
				if replyText != "[qqofficial] <张三> 回复第一行\n\n回复第三行" {
					t.Fatalf("QQ multiline reply lost text or attribution: %q", replyText)
				}

				longText := "开头\n\n" + strings.Repeat("中文 保留  ", 120) + "\n结尾\n"
				push("QQ_LONG", 3, longText, "")
				want = "[qqofficial] <张三> " + longText
				var copied strings.Builder
				var firstID, lastID, correlation string
				batches := 0
				for copied.Len() < len(want) {
					start, content, lines := readMultiline(t, irc)
					if !utf8.ValidString(content) || len(content) > scenario.maxBytes || lines > scenario.maxLines {
						t.Fatalf("exceeded limits: %d bytes, %d fragments", len(content), lines)
					}
					id, _ := start.Tags.Get("msgid")
					token, _ := start.Tags.Get("+matterbridge/id")
					if batches == 0 {
						firstID, correlation = id, token
					}
					if id == "" || token == "" || token != correlation {
						t.Fatalf("QQ batch lost message identity: %s", start.String())
					}
					lastID = id
					copied.WriteString(content)
					batches++
				}
				if copied.String() != want || (scenario.maxBytes == 256 && batches < 2) {
					t.Fatalf("QQ long text changed or was not batched: %d batches, got %q; want %q", batches, copied.String(), want)
				}

				// Replies to any emitted batch resolve back to the same QQ message.
				irc.send(t, "@+draft/reply="+lastID+" PRIVMSG #qq :回复长消息\r\n")
				_ = replyIRCMessage(t, irc, "回复长消息")
				request = receive(t, requests)
				if reference, ok := request["message_reference"].(map[string]any); !ok || reference["message_id"] != "REFIDX_QQ_LONG" || request["msg_id"] != "QQ_LONG" {
					t.Fatalf("batch reply did not resolve to the original QQ message: %+v", request)
				}
				if content, _ := request["content"].(string); !strings.HasSuffix(content, "回复长消息") {
					t.Fatalf("QQ reply lost text: %+v", request)
				}
				waitLog(t, process.logPath, "mID qqofficial.qq: OUT2", 1)
				push("QQ_CHILD", 4, "再回复第一行\n再回复第二行", "REFIDX_QQ_LONG")
				child, content, _ := readMultiline(t, irc)
				assertIRCReply(t, child, firstID)
				if content != "[qqofficial] <张三> 再回复第一行\n再回复第二行" {
					t.Fatalf("native QQ reply lost multiline text: %q", content)
				}
				assertQQOfficialQuiet(t, irc, requests)
			})
		}
	}
}

func assertQQOfficialMultilineContent(t *testing.T, request map[string]any, want string, markdown bool) {
	t.Helper()
	content, _ := request["content"].(string)
	if markdown {
		md, ok := request["markdown"].(map[string]any)
		if !ok || request["msg_type"] != float64(2) || request["content"] != nil {
			t.Fatalf("multiline text did not use Markdown: %+v", request)
		}
		content, _ = md["content"].(string)
	} else if request["markdown"] != nil || request["msg_type"] != float64(0) {
		t.Fatalf("default multiline did not use plain text: %+v", request)
	}
	if content != want {
		t.Fatalf("QQ multiline changed: got %q; want %q", content, want)
	}
}

func assertQQOfficialQuiet(t *testing.T, irc *ircClient, requests <-chan map[string]any) {
	t.Helper()
	timer := time.NewTimer(300 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case request := <-requests:
			t.Fatalf("unexpected QQ message (possible echo or fragmented batch): %+v", request)
		case line, ok := <-irc.lines:
			if !ok {
				t.Fatal("IRC disconnected")
			}
			if strings.Contains(line, " PRIVMSG ") || strings.Contains(line, " draft/multiline ") {
				t.Fatalf("unexpected IRC message (possible echo): %s", line)
			}
		case <-timer.C:
			return
		}
	}
}
