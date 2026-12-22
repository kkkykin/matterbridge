package qqofficial

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
)

const renderedFixture = `[群聊的聊天记录]
=== 消息 1 ===
[消息内容] <faceType=1,faceId="0">
[发送者] Alice
[附件1] 类型:图片 文件名:photo.png 尺寸:112x88 大小:1.7KB URL:https://multimedia.nt.qq.com.cn/download?fileid=same&rkey=first&spec=0

=== 消息 2 ===
[消息内容] hello @Bob
[发送者] Bob

=== 消息 3 ===
[消息内容] last message
[发送者] Carol

=== 消息 4 ===
[消息内容] <faceType=1,faceId="0">
[发送者] Alice
[附件1] 类型:图片 文件名:photo.png 尺寸:112x88 大小:1.7KB URL:https://multimedia.nt.qq.com.cn/download?fileid=same&rkey=second&spec=0

=== 消息 5 ===
[消息内容] hello @Bob
[发送者] Bob

=== 消息 6 ===
[消息内容] last message
[发送者] Carol
`

func TestRenderedTranscriptCopiesAndLiteralMentions(t *testing.T) {
	all := renderedTranscript("all", renderedFixture, 1)
	if len(all.Nodes) != 6 {
		t.Fatalf("default removed actual repeated records: %d", len(all.Nodes))
	}
	collapsed := renderedTranscript("confirmed-copy", renderedFixture, 2)
	if len(collapsed.Nodes) != 3 || collapsed.Nodes[0].Username != "Alice" ||
		!strings.Contains(collapsed.Nodes[0].Text, "![photo.png](https://") || collapsed.Nodes[1].Text != "hello @Bob" {
		t.Fatalf("rendered transcript lost authors, attachments or text: %+v", collapsed)
	}
	different := strings.Replace(renderedFixture, "[消息内容] last message\n[发送者] Carol\n", "[消息内容] changed\n[发送者] Carol\n", 1)
	if len(renderedTranscript("different", different, 2).Nodes) != 6 {
		t.Fatal("nonidentical sequences were collapsed")
	}
	if len(renderedTranscript("plain", "=== 消息 1 ===\n[消息内容] ordinary text", 2).Nodes) != 0 {
		t.Fatal("unmarked text was treated as a platform transcript")
	}
}

func TestRenderedTranscriptMissingNestedContent(t *testing.T) {
	text := `[群聊的聊天记录]
=== 消息 1 ===
[消息内容] [卡片消息] 合并转发消息
摘要: [聊天记录]
[发送者] Nested Author
`
	forward := renderedTranscript("nested", text, 1)
	if len(forward.Nodes) != 1 || !strings.Contains(forward.Nodes[0].Text, "平台仅下发摘要") {
		t.Fatalf("missing nested content was not disclosed: %+v", forward)
	}
}

func TestRenderedTranscriptNestedForwardHeadings(t *testing.T) {
	text := `[群聊的聊天记录]
=== 消息 1 ===
[消息内容] 回复 3
[发送者] Sender
[关联消息]
--- 第1条 ---
    [消息内容] 3
    [消息类型] 引用消息

=== 消息 2 ===
[消息内容] [群聊的聊天记录]
[发送者] Sender
[消息类型] 合并转发消息
[关联消息]
--- 第1条 ---
    [消息内容] 1
    [发送者] Alice
--- 第2条 ---
    [消息内容] @Sender 回复 3
    [发送者] Bob [甲]
    [关联消息]
    --- 第1条 ---
        [消息内容] 3
        [消息类型] 引用消息
--- 第3条 ---
    [消息内容] [群聊的聊天记录]
    [发送者] Carol
    [消息类型] 合并转发消息
    [关联消息]
    --- 第1条 ---
        [消息内容] 内层消息
        [发送者] Dave
    --- 第2条 ---
        [发送者] Eve
        [附件1] 类型:图片 文件名:photo.jpg URL:https://example.org/photo.jpg
--- 第4条 ---
    [消息内容] 平台提供的名字
    [发送者] 未知用户
--- 第5条 ---
    [消息内容] 未提供名字
`
	want := `# Sender
回复 3
[关联消息]
--- 第1条 ---
    [消息内容] 3
    [消息类型] 引用消息

# Sender
[群聊的聊天记录]
[消息类型] 合并转发消息

## Alice
1

## Bob \[甲\]
@Sender 回复 3
[关联消息]
--- 第1条 ---
    [消息内容] 3
    [消息类型] 引用消息

## Carol
[群聊的聊天记录]
[消息类型] 合并转发消息

### Dave
内层消息

### Eve
![photo.jpg](https://example.org/photo.jpg)

## 未知用户
平台提供的名字

## 未知作者
未提供名字
`
	file := transcriptFile(renderedTranscript("nested", text, 1))
	if got := string(*file.Data); got != want {
		t.Fatalf("nested forward lost hierarchy, authors or reply previews:\n%s", got)
	}

	// Copy comparison must include the authors inside the nested records.
	records := strings.TrimPrefix(text, "[群聊的聊天记录]\n")
	duplicate := text + records
	file = transcriptFile(renderedTranscript("copies", duplicate, 2))
	if got := string(*file.Data); got != want {
		t.Fatalf("identical nested copies were not collapsed:\n%s", got)
	}
	changed := text + strings.Replace(records, "[发送者] Alice", "[发送者] Other", 1)
	if got := renderedTranscript("different-authors", changed, 2); len(got.Nodes) != 4 {
		t.Fatalf("different nested authors were collapsed: %+v", got)
	}
}

func TestRenderedTranscriptNestedForwardLimits(t *testing.T) {
	const record = "[消息内容] [群聊的聊天记录]\n[发送者] Parent\n[消息类型] 合并转发消息\n[关联消息]\n"
	const child = "--- 第1条 ---\n    [消息内容] child\n    [发送者] Child\n"
	t.Run("nodes", func(t *testing.T) {
		text := "[群聊的聊天记录]\n=== 消息 1 ===\n" + record + strings.Repeat(child, 205)
		file := transcriptFile(renderedTranscript("nodes", text, 1))
		markdown := string(*file.Data)
		if strings.Count(markdown, "## Child\n") != 199 || !strings.HasSuffix(markdown, "[聊天记录已截断]\n") {
			t.Fatalf("nested records bypassed node limit: %s", markdown)
		}
	})
	t.Run("depth", func(t *testing.T) {
		nested := child
		for i := 0; i < 10; i++ {
			nested = "--- 第1条 ---\n    " + strings.ReplaceAll(strings.TrimSuffix(record+nested, "\n"), "\n", "\n    ") + "\n"
		}
		file := transcriptFile(renderedTranscript("depth", "[群聊的聊天记录]\n=== 消息 1 ===\n"+record+nested, 1))
		markdown := string(*file.Data)
		if strings.Count(markdown, " Parent\n") != 8 || strings.Contains(markdown, "#######") ||
			!strings.HasSuffix(markdown, "[聊天记录已截断]\n") {
			t.Fatalf("nested records bypassed depth or Markdown heading limit: %s", markdown)
		}
	})
	t.Run("body", func(t *testing.T) {
		text := "[群聊的聊天记录]\n=== 消息 1 ===\n" + record + strings.Replace(child, "child", strings.Repeat("界", 50000), 1)
		forward := renderedTranscript("body", text, 1)
		if len(forward.Nodes) != 2 || len(forward.Nodes[0].Text) > 128<<10 || forward.Nodes[1].Text != "[聊天记录已截断]" {
			t.Fatalf("nested records bypassed body limit: nodes=%d", len(forward.Nodes))
		}
	})
}

func TestNestedForwardEventCreatesMarkdownFile(t *testing.T) {
	raw, err := os.ReadFile("testdata/nested-forward.json")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/nested-forward.md")
	if err != nil {
		t.Fatal(err)
	}
	var event payload
	if err := json.Unmarshal(raw, &event); err != nil {
		t.Fatal(err)
	}
	for _, copies := range []string{"1", "2"} {
		t.Run("copies="+copies, func(t *testing.T) {
			q := newMockQQ(t)
			b := newTestBridge(t, q, "RenderedForwardCopies="+copies)
			q.mu.Lock()
			socket := q.sockets[len(q.sockets)-1]
			q.mu.Unlock()
			if err := socket.write(event); err != nil {
				t.Fatal(err)
			}
			got := received(t, b)
			if got.ID != "nested-forward" || got.Channel != "G1" || got.Username != "Sender" ||
				got.UserID != "OPENID_TEST" || got.Text != "[聊天记录]" || len(got.Extra["file"]) != 1 {
				t.Fatalf("nested event was dropped or lost its source: %+v", got)
			}
			file := got.Extra["file"][0].(config.FileInfo)
			if file.Name != "qq_forward.md" || file.Data == nil || string(*file.Data) != string(want) {
				t.Fatalf("nested event Markdown differs: %+v", file)
			}
		})
	}
}

func TestType102ContentCreatesMarkdownFile(t *testing.T) {
	for _, title := range []string{"[群聊的聊天记录]", "[示例用户的聊天记录]", "[Example User🙂的聊天记录]"} {
		t.Run(title, func(t *testing.T) {
			testType102ContentCreatesMarkdownFile(t, title)
		})
	}
}

func testType102ContentCreatesMarkdownFile(t *testing.T, title string) {
	t.Helper()
	q := newMockQQ(t)
	b := newTestBridge(t, q, "RenderedForwardCopies=2")
	message := testMessage("formatted", "G1", strings.Replace(renderedFixture, "[群聊的聊天记录]", title, 1))
	message.Type = 102
	q.push(t, "GROUP_MESSAGE_CREATE", message)
	got := received(t, b)
	if len(got.Extra["file"]) != 1 || len(got.Extra[config.ExtraForward]) != 0 || got.Text != "[聊天记录]" || len(got.MentionParts) != 1 || got.MentionParts[0].Kind != config.MentionLiteral {
		t.Fatalf("formatted history leaked into live text/mention processing: %+v", got)
	}
	file := got.Extra["file"][0].(config.FileInfo)
	if file.Name != "qq_forward.md" || file.Data == nil || file.Size != int64(len(*file.Data)) {
		t.Fatalf("invalid Markdown attachment: %+v", file)
	}
	text := string(*file.Data)
	if strings.Count(text, "# Alice\n") != 1 || !strings.Contains(text, "# Bob\nhello @Bob\n") ||
		!strings.Contains(text, "![photo.png](https://multimedia.nt.qq.com.cn/download?fileid=same&rkey=first&spec=0)") {
		t.Fatalf("Markdown lost authors, literal mentions, attachments or copy handling: %s", text)
	}
}

func TestRenderedTranscriptMarkdownContent(t *testing.T) {
	text := `[示例用户的聊天记录]
=== 消息 1 ===
[发送者] 用户甲
[附件1] 类型:图片 文件名:photo.jpg 尺寸:690x1494 大小:163.8KB URL:https://example.org/photo.jpg?rkey=original&spec=0

=== 消息 2 ===
[消息内容] 示例消息
第二行
[发送者] 用户乙

=== 消息 3 ===
[消息内容] @用户甲
[发送者] 用户丙
[关联消息]
--- 第1条 ---
    [消息内容] [图片]
    [消息类型] 引用消息

=== 消息 4 ===
[发送者] 用户丙
[附件1] 类型:动图 文件名:animation.jpg 尺寸:240x240 大小:835.7KB URL:https://example.org/animation.gif

=== 消息 5 ===
[消息内容] [卡片消息] 合并转发消息
摘要: [聊天记录]
[发送者] 用户丁
`
	file := transcriptFile(renderedTranscript("sample", text, 1))
	markdown := string(*file.Data)
	for _, want := range []string{
		"# 用户甲\n![photo.jpg](https://example.org/photo.jpg?rkey=original&spec=0)\n",
		"# 用户乙\n示例消息\n第二行\n",
		"# 用户丙\n@用户甲\n[关联消息]\n--- 第1条 ---\n    [消息内容] [图片]",
		"# 用户丙\n![animation.jpg](https://example.org/animation.gif)\n",
		"# 用户丁\n[卡片消息] 合并转发消息\n摘要: [聊天记录]\n[嵌套转发：平台仅下发摘要，未提供内部记录]\n",
	} {
		if !strings.Contains(markdown, want) {
			t.Fatalf("Markdown missing %q: %s", want, markdown)
		}
	}
}

func TestRenderedTranscriptRequiresTitleAndRecords(t *testing.T) {
	for _, text := range []string{
		"=== 消息 1 ===\n[消息内容] ordinary text",
		"[示例用户的聊天记录]",
		"[示例用户的聊天记录] ordinary text\n=== 消息 1 ===\n[消息内容] hello",
		"ordinary text\n[示例用户的聊天记录]\n=== 消息 1 ===\n[消息内容] hello",
	} {
		if got := renderedTranscript("ordinary", text, 1); len(got.Nodes) != 0 {
			t.Fatalf("text without a transcript title and records was converted: %q", text)
		}
	}
}

func TestTranscriptAttachmentMarkdown(t *testing.T) {
	for _, test := range []struct {
		name string
		file attachment
		want string
	}{
		{"image escaping", attachment{Type: "image/png", Name: "a[b].png", URL: "https://example.org/a(b).png?rkey=x&spec=0"}, `![a\[b\].png](https://example.org/a%28b%29.png?rkey=x&spec=0)`},
		{"file", attachment{Name: "archive.zip", URL: "https://example.org/archive.zip"}, "[archive.zip](https://example.org/archive.zip)"},
		{"video", attachment{Type: "video/mp4", Name: "clip.mp4", URL: "https://example.org/clip.mp4"}, "[clip.mp4](https://example.org/clip.mp4)"},
		{"voice WAV", attachment{Type: "audio/amr", Name: "voice.amr", URL: "https://example.org/voice.amr", WAV: "https://example.org/voice.wav"}, "[voice.amr](https://example.org/voice.wav)"},
		{"missing URL", attachment{Type: "image/png", Name: "photo.png"}, "[图片 photo.png]"},
		{"invalid URL", attachment{Name: "bad.txt", URL: "javascript://alert(1)"}, "[文件 bad.txt]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := transcriptAttachment(test.file); got != test.want {
				t.Fatalf("got %q, want %q", got, test.want)
			}
		})
	}
	file := transcriptFile(&config.MessageForward{Nodes: []config.ForwardNode{
		{Username: "Alice\n# Bob", Text: "hello"}, {Text: "[聊天记录已截断]"},
	}})
	if got := string(*file.Data); got != "# Alice \\# Bob\nhello\n\n[聊天记录已截断]\n" {
		t.Fatalf("author or truncation marker was corrupted: %s", got)
	}
}
