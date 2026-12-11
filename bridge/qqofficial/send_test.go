package qqofficial

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"reflect"
	"strings"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
)

func TestExplicitOpenIDMentionsWithoutCachedMembers(t *testing.T) {
	for _, scenario := range []struct {
		options string
		native  bool
	}{
		{"UseMarkdown=true", true},
		{"", false},
		{"UseMarkdown=true\nAllowMention=[]", false},
		{"UseMarkdown=true\nAllowMention=['everyone']", false},
	} {
		t.Run(scenario.options, func(t *testing.T) {
			q := newMockQQ(t)
			b := newTestBridge(t, q, scenario.options)
			const openid = "7A3B9C1D5E2F4A6B8C0D1E3F5A7B9C2D"
			text := "@{LITERAL} @{" + openid + "} hi"
			id, err := b.Send(config.Message{Channel: "G1", Text: text, Username: "@{PREFIX} ",
				MentionParts: []config.MentionPart{
					{Text: "@{LITERAL} ", Kind: config.MentionLiteral},
					{Text: "@{" + openid + "} hi", Kind: config.MentionText},
				},
				Quote: &config.MessageQuote{Username: "@{QUOTEAUTHOR}", Text: "@{QUOTE}"},
				Extra: map[string][]any{"file": {config.FileInfo{Name: "@{FILE}.txt", Comment: "@{COMMENT}"}}},
			})
			if err != nil || id != "OUT1" {
				t.Fatalf("cold send failed: id=%s err=%v", id, err)
			}
			calls := q.messages()
			if len(calls) != 1 || calls[0].Body["msg_id"] != nil {
				t.Fatalf("explicit mention required an incoming message: %+v", calls)
			}
			body := calls[0].Body
			content, _ := body["content"].(string)
			if scenario.native {
				md, ok := body["markdown"].(map[string]any)
				if !ok || body["msg_type"] != float64(2) || body["content"] != nil {
					t.Fatalf("explicit openid did not use Markdown: %+v", body)
				}
				content, _ = md["content"].(string)
				if strings.Count(content, "<qqbot-at-user") != 1 || !strings.Contains(content, `<qqbot-at-user id="`+openid+`" /> hi`) {
					t.Fatalf("explicit openid lost or literal fields became mentions: %s", content)
				}
			} else if body["msg_type"] != float64(0) || body["markdown"] != nil || !strings.Contains(content, text) {
				t.Fatalf("explicit mention bypassed Markdown/AllowMention settings: %+v", body)
			}
			for _, literal := range []string{"@{LITERAL}", "@{PREFIX}", "@{QUOTEAUTHOR}", "@{QUOTE}", "@{FILE}", "@{COMMENT}"} {
				if !strings.Contains(content, literal) {
					t.Fatalf("literal field changed: %s missing in %s", literal, content)
				}
			}
		})
	}
}

func TestExplicitOpenIDMentionParsing(t *testing.T) {
	for _, scenario := range []struct {
		text string
		ids  []string
	}{
		{"@{OPENID} hi", []string{"OPENID"}},
		{"（@{A1_b-C}），@{SECOND}.", []string{"A1_b-C", "SECOND"}},
		{"@{OPENID} @Bob", []string{"OPENID", "KNOWN"}},
		{"@{" + strings.Repeat("A", 128) + "}", []string{strings.Repeat("A", 128)}},
		{"@OPENID", nil},
		{"word@{OPENID}", nil},
		{"@{OPENID}suffix", nil},
		{"@{}", nil},
		{"@{OPENID", nil},
		{"@{two words}", nil},
		{"@{昵称}", nil},
		{"@{OPEN/ID}", nil},
		{"@{OPEN\"ID}", nil},
		{"@{{OPENID}}", nil},
		{"@{@{OPENID}}", nil},
		{"@{" + strings.Repeat("A", 129) + "}", nil},
		{"@{all}", nil},
		{"https://example.org/@{OPENID} www.example.org/@{OPENID}", nil},
		{"[CQ:at,qq=@{OPENID}] <tag value=\"@{OPENID}\">", nil},
	} {
		t.Run(scenario.text, func(t *testing.T) {
			parts := parseMentions(scenario.text, map[string]string{"Bob": "KNOWN"}, true, true)
			var ids []string
			var original strings.Builder
			for _, part := range parts {
				original.WriteString(part.Text)
				if part.Kind == config.MentionUser {
					ids = append(ids, part.UserID)
				}
			}
			if original.String() != scenario.text || !reflect.DeepEqual(ids, scenario.ids) {
				t.Fatalf("mention parsing changed text or targets: text=%q ids=%v want=%v", original.String(), ids, scenario.ids)
			}
		})
	}
}

func TestMarkdownMultilineMessages(t *testing.T) {
	const document = "# 标题\n**粗体** [链接](https://example.org/a?q=1&b=2 \"说明\")\n`code`"
	for _, scenario := range []struct {
		name, options, text, username, wantMarkdown string
	}{
		{name: "default", text: document},
		{name: "disabled", options: "UseMarkdown=false", text: document},
		{name: "enabled", options: "UseMarkdown=true", text: document, wantMarkdown: document},
		{name: "plain multiline", options: "UseMarkdown=true", text: "第一行\n第二行", wantMarkdown: "第一行\n第二行"},
		{name: "blank lines", options: "UseMarkdown=true", text: "第一行\n\n第三行\n", wantMarkdown: "第一行\n\n第三行\n"},
		{name: "list", options: "UseMarkdown=true", text: "- 第一项\n- **第二项**", wantMarkdown: "- 第一项\n- **第二项**"},
		{name: "code block", options: "UseMarkdown=true", text: "```go\nfmt.Println(\"hello\")\n```", wantMarkdown: "```go\nfmt.Println(\"hello\")\n```"},
		{name: "nickname prefix", options: "UseMarkdown=true", text: document, username: "Bob *IRC* ", wantMarkdown: "Bob \\*IRC\\* \n" + document},
		{name: "CRLF", options: "UseMarkdown=true", text: "第一行\r\n第二行", wantMarkdown: "第一行\n第二行"},
		{name: "single line", options: "UseMarkdown=true", text: "# 标题"},
		{name: "single line formatting", options: "UseMarkdown=true", text: "**正文** [链接](https://example.org)"},
		{name: "newline only in prefix", options: "UseMarkdown=true", text: "正文", username: "Bob\n"},
		{name: "heading after first line", options: "UseMarkdown=true", text: "正文\n# 标题", wantMarkdown: "正文\n# 标题"},
		{name: "level two heading", options: "UseMarkdown=true", text: "## 标题\n正文", wantMarkdown: "## 标题\n正文"},
		{name: "leading space", options: "UseMarkdown=true", text: " # 标题\n正文", wantMarkdown: " # 标题\n正文"},
		{name: "missing space", options: "UseMarkdown=true", text: "#标题\n正文", wantMarkdown: "#标题\n正文"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			q := newMockQQ(t)
			b := newTestBridge(t, q, scenario.options)
			if _, err := b.Send(config.Message{Channel: "G1", Text: scenario.text, Username: scenario.username}); err != nil {
				t.Fatal(err)
			}
			calls := q.messages()
			if len(calls) != 1 {
				t.Fatalf("expected one message, got %+v", calls)
			}
			body := calls[0].Body
			if scenario.wantMarkdown != "" {
				md, ok := body["markdown"].(map[string]any)
				if !ok || body["msg_type"] != float64(2) || body["content"] != nil || md["content"] != scenario.wantMarkdown || md["force_verify_image_resource"] != nil {
					t.Fatalf("Markdown multiline text or formatting lost: %+v", body)
				}
			} else if body["msg_type"] != float64(0) || body["markdown"] != nil || body["content"] != scenario.username+scenario.text {
				t.Fatalf("message unexpectedly used Markdown or changed text: %+v", body)
			}
		})
	}
}

func TestMarkdownMultilineKeepsMentionPermissions(t *testing.T) {
	for _, scenario := range []struct{ options, mention string }{
		{"UseMarkdown=true", `<qqbot-at-user id="OPENID" />`},
		{"UseMarkdown=true\nAllowMention=[]", "@{OPENID}"},
	} {
		t.Run(scenario.options, func(t *testing.T) {
			q := newMockQQ(t)
			b := newTestBridge(t, q, scenario.options)
			if _, err := b.Send(config.Message{Channel: "G1", Text: "第一行\n@{LITERAL} *literal* @{OPENID} **正文** <qqbot-at-everyone />",
				MentionParts: []config.MentionPart{
					{Text: "第一行\n", Kind: config.MentionText},
					{Text: "@{LITERAL} *literal*", Kind: config.MentionLiteral},
					{Text: " @{OPENID} **正文** <qqbot-at-everyone />", Kind: config.MentionText},
				},
			}); err != nil {
				t.Fatal(err)
			}
			body := q.messages()[0].Body
			md, ok := body["markdown"].(map[string]any)
			want := "第一行\n@{LITERAL} \\*literal\\* " + scenario.mention + " **正文** ＜qqbot-at-everyone />"
			if !ok || body["msg_type"] != float64(2) || md["content"] != want {
				t.Fatalf("Markdown multiline text bypassed mention permissions or changed formatting: %+v", body)
			}
		})
	}
}

func TestMarkdownDisabled(t *testing.T) {
	for _, option := range []string{"", "UseMarkdown=false"} {
		t.Run(fmt.Sprintf("config=%q", option), func(t *testing.T) {
			q := newMockQQ(t)
			b := newTestBridge(t, q, option)
			q.push(t, "GROUP_MESSAGE_CREATE", testMessage("M1", "G1", "hello"))
			received(t, b)
			text := "@Group Alice *italic* _underlined_"
			if _, err := b.Send(config.Message{Channel: "G1", Text: text, MentionParts: []config.MentionPart{
				{Text: "@Group Alice", Kind: config.MentionUser, UserID: "U1", Account: b.Account, Channel: "G1"},
				{Text: " *italic* _underlined_", Kind: config.MentionText},
			}}); err != nil {
				t.Fatal(err)
			}
			var buffer bytes.Buffer
			if err := png.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
				t.Fatal(err)
			}
			data := buffer.Bytes()
			q.setHook(func(call apiCall) (int, any) {
				if strings.HasSuffix(call.Path, "/files") {
					return 200, map[string]string{"file_info": call.Body["file_name"].(string)}
				}
				return 0, nil
			})
			id, err := b.Send(config.Message{Channel: "G1", Text: text, Username: "Bob ", ParentID: "M1", Extra: map[string][]any{
				"file":               {config.FileInfo{Name: "one.png", Data: &data}, config.FileInfo{Name: "two.png", Data: &data}},
				"irc_media_filename": {false, false},
			}})
			if err != nil || id != "OUT2" {
				t.Fatalf("native image send failed: id=%s err=%v", id, err)
			}
			calls := q.messages()
			if len(calls) != 3 || calls[0].Body["msg_type"] != float64(0) || calls[0].Body["content"] != text {
				t.Fatalf("default text changed or unexpected messages: %+v", calls)
			}
			for _, call := range calls {
				if call.Body["markdown"] != nil || call.Body["msg_type"] == float64(2) {
					t.Fatalf("Markdown emitted while disabled: %+v", call.Body)
				}
			}
			for i, name := range []string{"one.png", "two.png"} {
				body := calls[i+1].Body
				if body["msg_type"] != float64(7) || body["media"].(map[string]any)["file_info"] != name {
					t.Fatalf("native images lost or reordered: %+v", body)
				}
			}
			if calls[1].Body["content"] != "Bob [回复 Group Alice：hello] "+text || calls[1].Body["message_reference"].(map[string]any)["message_id"] != "REFIDX_M1" || calls[2].Body["content"] != nil || calls[2].Body["message_reference"] != nil {
				t.Fatalf("caption/reference duplicated or lost: %+v", calls)
			}
			q.mu.Lock()
			defer q.mu.Unlock()
			uploads := 0
			for _, call := range q.calls {
				if strings.HasPrefix(call.Path, "/v2/media-images") {
					t.Fatalf("Markdown material API used while disabled: %s", call.Path)
				}
				if strings.HasSuffix(call.Path, "/files") {
					uploads++
					if call.Body["file_type"] != float64(1) || call.Body["file_data"] != base64.StdEncoding.EncodeToString(data) || call.Body["srv_send_msg"] != false {
						t.Fatalf("native image upload used incorrect type/data: %+v", call.Body)
					}
				}
			}
			if uploads != 2 {
				t.Fatalf("native images uploaded %d times", uploads)
			}
		})
	}
}

func TestPlainReplyKeepsReadableQuoteWithNativeReference(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "")
	q.push(t, "GROUP_MESSAGE_CREATE", testMessage("M1", "G1", "original message"))
	received(t, b)
	if _, err := b.Send(config.Message{Channel: "G1", Text: "reply", Username: "Bob ", ParentID: "M1"}); err != nil {
		t.Fatal(err)
	}
	body := q.messages()[0].Body
	if body["msg_type"] != float64(0) || body["content"] != "Bob [回复 Group Alice：original message] reply" || body["message_reference"].(map[string]any)["message_id"] != "REFIDX_M1" {
		t.Fatalf("plain reply lost its readable quote or native index: %+v", body)
	}
}

func TestPlainMentionUsesScopedMemberNickname(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "AllowMention=[]")
	q.push(t, "GROUP_MESSAGE_CREATE", testMessage("M1", "G1", "hello"))
	received(t, b)
	parts := []config.MentionPart{
		{Text: "@Alice/qqofficial", Kind: config.MentionUser, UserID: "U1", Account: b.Account, Channel: "G1"},
		{Text: " hi", Kind: config.MentionText},
	}
	for _, scenario := range []struct{ channel, text, want string }{
		{"G1", "@Alice/qqofficial hi", "@Group Alice hi"},
		{"G2", "@Alice/qqofficial hi", "@Alice/qqofficial hi"},
		{"G1", "rewritten", "rewritten"},
	} {
		if _, err := b.Send(config.Message{Channel: scenario.channel, Text: scenario.text, MentionParts: parts}); err != nil {
			t.Fatal(err)
		}
		calls := q.messages()
		body := calls[len(calls)-1].Body
		if body["msg_type"] != float64(0) || body["markdown"] != nil || body["content"] != scenario.want {
			t.Fatalf("plain mention crossed a scope, used Markdown or ignored rewriting: %+v", body)
		}
	}
}

func TestNativeImageUploadFailurePreservesLink(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "")
	var buffer bytes.Buffer
	png.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, 1, 1)))
	data := buffer.Bytes()
	q.setHook(func(call apiCall) (int, any) {
		if strings.HasSuffix(call.Path, "/files") {
			return 403, map[string]int{"err_code": 11253}
		}
		return 0, nil
	})
	if _, err := b.Send(config.Message{Channel: "G1", Text: "picture", Extra: map[string][]any{
		"file":               {config.FileInfo{Name: "photo.png", Data: &data, URL: "https://example.org/photo.png"}},
		"irc_media_filename": {false},
	}}); err != nil {
		t.Fatal(err)
	}
	calls := q.messages()
	if len(calls) != 1 || calls[0].Body["msg_type"] != float64(0) || calls[0].Body["content"] != "picture\nhttps://example.org/photo.png" {
		t.Fatalf("native upload failure lost its plain link fallback: %+v", calls)
	}
}

func TestNativeImagePartialFailureReturnsFirstReceipt(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "")
	var buffer bytes.Buffer
	png.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, 1, 1)))
	data := buffer.Bytes()
	q.setHook(func(call apiCall) (int, any) {
		if strings.HasSuffix(call.Path, "/messages") && q.ids.Load() == 1 {
			return 403, map[string]int{"err_code": 11253}
		}
		return 0, nil
	})
	id, err := b.Send(config.Message{Channel: "G1", Text: "photos", Extra: map[string][]any{
		"file":               {config.FileInfo{Name: "one.png", Data: &data}, config.FileInfo{Name: "two.png", Data: &data}},
		"irc_media_filename": {false, false},
	}})
	if id != "OUT1" || err == nil || len(q.messages()) != 2 {
		t.Fatalf("partial failure hidden or retried: id=%s err=%v calls=%d", id, err, len(q.messages()))
	}
}

func TestNativeImageChunkUploadKeepsImageType(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "")
	if _, err := uploadMedia(context.Background(), b.api, "G1", bytes.Repeat([]byte("x"), (5<<20)+1), "large.png", 1); err != nil {
		t.Fatal(err)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, call := range q.calls {
		if strings.HasSuffix(call.Path, "/upload_prepare") || strings.HasSuffix(call.Path, "/files") {
			if call.Body["file_type"] != float64(1) {
				t.Fatalf("chunked image uploaded as a file: %+v", call.Body)
			}
		}
	}
}
