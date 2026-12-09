package birc

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lrstanley/girc"
	"github.com/matterbridge-org/matterbridge/bridge/config"
)

func multilineEvent(t *testing.T, line string) girc.Event {
	t.Helper()
	e := girc.ParseEvent(line)
	if e == nil {
		t.Fatalf("invalid fixture: %q", line)
	}
	return *e
}

func TestIRCMultilineReceive(t *testing.T) {
	for _, command := range []string{girc.PRIVMSG, girc.NOTICE} {
		t.Run(command, func(t *testing.T) {
			b := replyTestBridge(t)
			b.i.Handlers.Add(girc.PRIVMSG, b.handleIRCMessage)
			b.i.Handlers.Add(girc.NOTICE, b.handleIRCMessage)
			b.replies.remember(config.Message{ID: "parent", Channel: "#a", Username: "Bob", Text: "original"}, "parent")
			for _, line := range []string{
				"@msgid=whole;+draft/reply=parent;account=alice :alice!u@host BATCH +one draft/multiline #a",
				"@batch=one :alice!u@host " + command + " #a :你好",
				"@batch=one;draft/multiline-concat :alice!u@host " + command + " #a : 世界  ",
				"@batch=one :alice!u@host " + command + " #a :",
				"@batch=one :alice!u@host " + command + " #a :最后一行",
			} {
				b.i.RunHandlers(girc.ParseEvent(line))
			}
			if len(b.Remote) != 0 {
				t.Fatal("forwarded an incomplete batch")
			}
			b.i.RunHandlers(girc.ParseEvent(":alice!u@host BATCH -one"))
			select {
			case message := <-b.Remote:
				if message.Text != "你好 世界  \n\n最后一行" || message.ID != "whole" || message.ParentID != "parent" || message.Username != "alice" {
					t.Fatalf("bad multiline message: %+v", message)
				}
				if (message.Event == config.EventNoticeIRC) != (command == girc.NOTICE) {
					t.Fatalf("lost NOTICE event: %+v", message)
				}
			case <-time.After(time.Second):
				t.Fatal("completed message was not forwarded")
			}
		})
	}
}

func TestIRCMultilineInterleavingAndEcho(t *testing.T) {
	b := replyTestBridge(t)
	b.replies.remember(config.Message{ID: "mb-own", Channel: "#a", Text: "own\nmessage"}, "")
	for _, line := range []string{
		"@msgid=own;+matterbridge/id=mb-own :bridge!u@host BATCH +own draft/multiline #a",
		"@msgid=other :alice!u@host BATCH +other draft/multiline #a",
		"@batch=own :bridge!u@host PRIVMSG #a :own",
		"@batch=other :alice!u@host PRIVMSG #a :other",
		"@batch=own :bridge!u@host PRIVMSG #a :message",
		"@batch=other :alice!u@host PRIVMSG #a :message",
		":bridge!u@host BATCH -own",
		":alice!u@host BATCH -other",
	} {
		b.i.RunHandlers(girc.ParseEvent(line))
	}
	if id := b.replies.wireID("#a", "mb-own"); id != "own" {
		t.Fatalf("batch echo did not bind ID: %q", id)
	}
	select {
	case message := <-b.Remote:
		if message.ID != "other" || message.Text != "other\nmessage" {
			t.Fatalf("bad interleaved message: %+v", message)
		}
	case <-time.After(time.Second):
		t.Fatal("missing message")
	}
}

func TestIRCUnrelatedBatchStillForwards(t *testing.T) {
	b := replyTestBridge(t)
	b.i.Handlers.Add(girc.PRIVMSG, b.handleIRCMessage)
	b.i.RunHandlers(girc.ParseEvent("@batch=unrelated :alice!u@host PRIVMSG #a :live message"))
	select {
	case message := <-b.Remote:
		if message.Text != "live message" {
			t.Fatalf("unrelated batch changed text: %+v", message)
		}
	case <-time.After(time.Second):
		t.Fatal("unrelated batch was dropped")
	}
}

func TestIRCMultilineInvalidAndReset(t *testing.T) {
	for _, invalid := range []string{
		"@batch=one :mallory!u@host PRIVMSG #a :spoofed",
		"@batch=one :alice!u@host PRIVMSG #b :wrong target",
		"@batch=one :alice!u@host NOTICE #a :mixed command",
		"@batch=one;draft/multiline-concat :alice!u@host PRIVMSG #a :",
		":alice!u@host BATCH +one draft/multiline #a",
	} {
		m := newIRCMultiline()
		m.handle(multilineEvent(t, ":alice!u@host BATCH +one draft/multiline #a"))
		m.handle(multilineEvent(t, "@batch=one :alice!u@host PRIVMSG #a :first"))
		m.handle(multilineEvent(t, invalid))
		if got := m.handle(multilineEvent(t, ":alice!u@host BATCH -one")); got != nil {
			t.Fatalf("accepted invalid batch %q: %+v", invalid, got)
		}
	}
	m := newIRCMultiline()
	m.handle(multilineEvent(t, ":server CAP * LS * :draft/multiline=max-bytes=4096,max-lines=16"))
	if got := m.sendLimits(); got != (ircMultilineLimits{4096, 16}) {
		t.Fatalf("lost limits from CAP LS continuation: %+v", got)
	}
	m.handle(multilineEvent(t, ":alice!u@host BATCH +one draft/multiline #a"))
	m.handle(multilineEvent(t, "@batch=one :alice!u@host PRIVMSG #a :first"))
	m.handle(girc.Event{Command: girc.DISCONNECTED})
	if m.sendLimits().maxBytes != 0 || len(m.batches) != 0 {
		t.Fatal("disconnect retained state")
	}
	m.handle(multilineEvent(t, ":server CAP * NEW :draft/multiline=max-bytes=2000"))
	m.handle(multilineEvent(t, ":server CAP * DEL :draft/multiline"))
	if m.sendLimits().maxBytes != 0 {
		t.Fatal("CAP DEL retained limits")
	}
	m.handle(multilineEvent(t, ":alice!u@host BATCH +huge draft/multiline #a"))
	m.handle(girc.Event{Command: girc.PRIVMSG, Source: &girc.Source{Name: "alice", Ident: "u", Host: "host"}, Params: []string{"#a", strings.Repeat("x", ircMultilineMaxBytes+1)}, Tags: girc.Tags{"batch": "huge"}})
	if batch := m.batches["huge"]; batch == nil || !batch.invalid || batch.text.Len() != 0 {
		t.Fatal("unbounded incomplete batch")
	}
}

func TestIRCMultilineLimits(t *testing.T) {
	for _, value := range []string{"", "max-lines=10", "max-bytes=0", "max-bytes=-1", "max-bytes=+10", "max-bytes=20x", "max-bytes=999999999999999999999999999", "max-bytes=10,max-lines=bad"} {
		if limits := parseMultilineLimits(value); limits.maxBytes != 0 {
			t.Errorf("accepted invalid limits %q: %+v", value, limits)
		}
	}
	if limits := parseMultilineLimits("max-bytes=100,new-option=foo"); limits != (ircMultilineLimits{100, 0}) {
		t.Fatalf("unknown option changed limits: %+v", limits)
	}
}

func TestIRCMultilineSplit(t *testing.T) {
	text := "\n你好  世界\n\n" + strings.Repeat("长行 ", 12) + "\n"
	for _, limits := range []ircMultilineLimits{{1000, 0}, {19, 3}, {10, 2}, {4, 1}} {
		batches, err := splitMultiline(text, 13, limits)
		if err != nil {
			t.Fatal(err)
		}
		var reconstructed strings.Builder
		var payload strings.Builder
		for bi, batch := range batches {
			if limits.maxLines > 0 && len(batch) > limits.maxLines {
				t.Fatalf("exceeded max-lines: %+v", batch)
			}
			bytes := 0
			for i, part := range batch {
				if !utf8.ValidString(part.text) || len(part.text) > 13 {
					t.Fatalf("invalid UTF-8 or oversized fragment: %+v", part)
				}
				if i != 0 && !part.concat {
					bytes++
				}
				bytes += len(part.text)
				payload.WriteString(part.text)
				// Across batches the protocol loses the continuation marker;
				// check byte accounting independently and exact text in one batch.
				if bi == 0 && i != 0 && !part.concat {
					reconstructed.WriteByte('\n')
				}
				if bi == 0 {
					reconstructed.WriteString(part.text)
				}
			}
			if bytes > limits.maxBytes {
				t.Fatalf("exceeded max-bytes: %d > %d", bytes, limits.maxBytes)
			}
		}
		if len(batches) == 1 && reconstructed.String() != text {
			t.Fatalf("lost text: %q", reconstructed.String())
		}
		if payload.String() != strings.ReplaceAll(text, "\n", "") {
			t.Fatalf("lost text across batches: %q", payload.String())
		}
	}
	if _, err := splitMultiline("中", 2, ircMultilineLimits{10, 0}); err != errMessageBudgetTooSmall {
		t.Fatalf("accepted too little room for UTF-8: %v", err)
	}
}

func TestIRCMultilineSendFallback(t *testing.T) {
	b := replyTestBridge(t)
	if _, requested := b.i.Config.SupportedCaps[ircMultilineCap]; !requested {
		t.Fatal("multiline capability was not requested")
	}
	b.prefixDone = true
	b.MessagePrefix = 40
	b.SetBool("MessageSplit", true)
	b.Local = make(chan config.Message, 100)
	message := config.Message{Channel: "#a", Username: "Alice: ", Text: "line one\n\n" + strings.Repeat("中文", 300)}
	if _, err := b.Send(message); err != nil {
		t.Fatal(err)
	}
	if len(b.Local) < 2 {
		t.Fatal("legacy fallback no longer splits messages")
	}
}
