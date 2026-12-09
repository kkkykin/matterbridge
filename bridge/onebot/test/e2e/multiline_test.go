//go:build integration && !noonebot && !noirc

package e2e

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lrstanley/girc"
)

func TestNativeMultiline(t *testing.T) {
	for _, tc := range []struct {
		name               string
		split, relay       bool
		maxBytes, maxLines int
		messageLength      int
	}{
		{"split", true, false, 4096, 16, 0},
		{"no_split", false, false, 4096, 16, 0},
		{"small_limits", true, false, 256, 3, 0},
		{"long_configured_lines", false, false, 4096, 16, 1024},
		{"relaymsg", true, true, 4096, 16, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			address := startErgo(t, "ascii", func(cfg map[string]any) {
				limits := cfg["limits"].(map[string]any)["multiline"].(map[string]any)
				limits["max-bytes"], limits["max-lines"] = tc.maxBytes, tc.maxLines
			})
			irc := connectIRC(t, address)
			irc.send(t, "CAP LS 302\r\nCAP REQ :batch message-tags echo-message draft/multiline\r\nNICK probe\r\nUSER probe 0 * :multiline test\r\nCAP END\r\n")
			irc.wait(t, func(line string) bool { return strings.Contains(line, " 001 probe ") })
			irc.send(t, "JOIN #multiline\r\n")
			irc.wait(t, func(line string) bool { return strings.Contains(line, " 366 probe #multiline ") })
			ob := newOneBot(t)
			nickFormat := "[{PROTOCOL}] <{NICK}> "
			if tc.relay {
				nickFormat = "{USERID}/{PROTOCOL}"
			}
			dir := t.TempDir()
			path := filepath.Join(dir, "multiline.toml")
			writeFile(t, path, []byte(fmt.Sprintf(`[onebot.qq]
Server=%q
Token="ob-test-token"
RemoteNickFormat="[{PROTOCOL}] <{NICK}> "
[irc.local]
Server=%q
Nick="qq-bridge"
Charset="utf-8"
UseRelayMsg=%t
MessageDelay=10
MessageSplit=%t
MessageLength=%d
RemoteNickFormat=%q
[[gateway]]
name="multiline"
enable=true
[[gateway.inout]]
account="irc.local"
channel="#multiline"
[[gateway.inout]]
account="onebot.qq"
channel="123"
`, ob.url, address, tc.relay, tc.split, tc.messageLength, nickFormat)))
			p := start(t, dir, "multiline-matterbridge", requiredEnv(t, "E2E_RELAY"), "-conf", path)
			peer := receive(t, ob.connections)
			irc.wait(t, func(line string) bool {
				return strings.Contains(line, ":qq-bridge!") && strings.Contains(line, " JOIN #multiline")
			})
			waitLog(t, p.logPath, "Now relaying messages", 1)
			if tc.relay {
				irc.send(t, "MODE #multiline +o qq-bridge\r\n")
				irc.wait(t, func(line string) bool { return strings.Contains(line, " MODE #multiline +o qq-bridge") })
			}

			// Server-to-client batch metadata belongs to the whole message, and
			// the OneBot action must preserve its newlines in a single send.
			irc.send(t, "BATCH +incoming draft/multiline #multiline\r\n@batch=incoming PRIVMSG #multiline :第一行\r\n@batch=incoming PRIVMSG #multiline :\r\n@batch=incoming PRIVMSG #multiline :第三行\r\nBATCH -incoming\r\n")
			incoming, body, _ := readMultiline(t, irc)
			incomingID, _ := incoming.Tags.Get("msgid")
			if incomingID == "" || body != "第一行\n\n第三行" {
				t.Fatalf("bad incoming batch: %s %q", incoming.String(), body)
			}
			copies := replyActions(t, ob, map[int64]string{123: ""}, "[irc] <probe> "+body)
			peer.send(t, event(123, 910, 888, []segment{
				{Type: "reply", Data: map[string]string{"id": copies[123]}},
				{Type: "text", Data: map[string]string{"text": "reply line one\nreply line two"}},
			}))
			if tc.relay {
				assertIRCReply(t, replyIRCMessage(t, irc, "reply line one"), incomingID)
				assertIRCReply(t, replyIRCMessage(t, irc, "reply line two"), incomingID)
				assertQuiet(t, irc, ob.actions)
				return
			}
			reply, replyBody, _ := readMultiline(t, irc)
			assertIRCReply(t, reply, incomingID)
			if replyBody != "[onebot] <群名片> reply line one\nreply line two" {
				t.Fatalf("bad multiline reply: %q", replyBody)
			}
			// girc's conservative prefix budget must not split a legal single
			// IRC line when MessageSplit=false and multiline is negotiated.
			singleLine := strings.Repeat("字", 135)
			peer.send(t, event(123, 912, 888, singleLine))
			if got := replyIRCMessage(t, irc, singleLine); got.Last() != "[onebot] <群名片> "+singleLine {
				t.Fatalf("legal single line was split: %s", got.String())
			}

			text := "开头\n\n" + strings.Repeat("中文 保留  ", 120) + "\n结尾\n"
			peer.send(t, event(123, 911, 888, text))
			want := "[onebot] <群名片> " + text
			var copied strings.Builder
			var firstID, correlation string
			for copied.Len() < len(want) {
				start, body, parts := readMultiline(t, irc)
				if !utf8.ValidString(body) || len(body) > tc.maxBytes || parts > tc.maxLines {
					t.Fatalf("exceeded negotiated limits: %d bytes, %d parts", len(body), parts)
				}
				id, _ := start.Tags.Get("msgid")
				token, _ := start.Tags.Get("+matterbridge/id")
				if firstID == "" {
					firstID, correlation = id, token
				}
				if id == "" || token == "" || token != correlation {
					t.Fatalf("lost logical message identity: %s", start.String())
				}
				copied.WriteString(body)
			}
			if copied.String() != want {
				t.Fatalf("multiline changed text: got %q; want %q", copied.String(), want)
			}

			// Bind the echoed batch ID back to the original QQ message.
			irc.send(t, "@+draft/reply="+firstID+" PRIVMSG #multiline :reply to QQ multiline\r\n")
			_ = replyIRCMessage(t, irc, "reply to QQ multiline")
			replyActions(t, ob, map[int64]string{123: "911"}, "[irc] <probe> reply to QQ multiline")
			assertQuiet(t, irc, ob.actions)
		})
	}
}

func readMultiline(t *testing.T, irc *ircClient) (*girc.Event, string, int) {
	t.Helper()
	var start *girc.Event
	irc.wait(t, func(line string) bool {
		e := girc.ParseEvent(line)
		if e != nil && e.Command == "BATCH" && len(e.Params) >= 3 && e.Params[1] == "draft/multiline" {
			start = e
			return true
		}
		return false
	})
	ref := strings.TrimPrefix(start.Params[0], "+")
	var text strings.Builder
	parts := 0
	irc.wait(t, func(line string) bool {
		e := girc.ParseEvent(line)
		if e == nil {
			return false
		}
		if e.Command == "BATCH" && len(e.Params) == 1 && e.Params[0] == "-"+ref {
			return true
		}
		if batch, _ := e.Tags.Get("batch"); batch == ref && (e.Command == girc.PRIVMSG || e.Command == girc.NOTICE) {
			wireBody := line
			if strings.HasPrefix(wireBody, "@") {
				_, wireBody, _ = strings.Cut(wireBody, " ")
			}
			if len(wireBody)+2 > 512 {
				t.Fatalf("multiline fragment exceeded IRC line length: %d", len(wireBody)+2)
			}
			_, concat := e.Tags.Get("draft/multiline-concat")
			if parts != 0 && !concat {
				text.WriteByte('\n')
			}
			text.WriteString(e.Last())
			parts++
		}
		return false
	})
	return start, text.String(), parts
}
