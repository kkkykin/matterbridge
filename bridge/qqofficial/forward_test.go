package qqofficial

import (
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

func TestType102ContentCreatesMarkdownFile(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "RenderedForwardCopies=2")
	message := testMessage("formatted", "G1", renderedFixture)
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
	text := `[群聊的聊天记录]
=== 消息 1 ===
[发送者] 梦碎念心
[附件1] 类型:图片 文件名:E3EF626DC0DA36EC97786ECF23E3F294.jpg 尺寸:690x1494 大小:163.8KB URL:https://example.org/photo.jpg?rkey=original&spec=0

=== 消息 2 ===
[消息内容] 6寸108的来了
第二行
[发送者] 沧海

=== 消息 3 ===
[消息内容] @梦碎念心
[发送者] 扬川
[关联消息]
--- 第1条 ---
    [消息内容] [图片]
    [消息类型] 引用消息

=== 消息 4 ===
[发送者] 扬川
[附件1] 类型:动图 文件名:animation.jpg 尺寸:240x240 大小:835.7KB URL:https://example.org/animation.gif

=== 消息 5 ===
[消息内容] [卡片消息] 合并转发消息
摘要: [聊天记录]
[发送者] 阿能
`
	file := transcriptFile(renderedTranscript("sample", text, 1))
	markdown := string(*file.Data)
	for _, want := range []string{
		"# 梦碎念心\n![E3EF626DC0DA36EC97786ECF23E3F294.jpg](https://example.org/photo.jpg?rkey=original&spec=0)\n",
		"# 沧海\n6寸108的来了\n第二行\n",
		"# 扬川\n@梦碎念心\n[关联消息]\n--- 第1条 ---\n    [消息内容] [图片]",
		"# 扬川\n![animation.jpg](https://example.org/animation.gif)\n",
		"# 阿能\n[卡片消息] 合并转发消息\n摘要: [聊天记录]\n[嵌套转发：平台仅下发摘要，未提供内部记录]\n",
	} {
		if !strings.Contains(markdown, want) {
			t.Fatalf("Markdown missing %q: %s", want, markdown)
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
