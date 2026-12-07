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
		!strings.Contains(collapsed.Nodes[0].Text, "[图片 photo.png]") || collapsed.Nodes[1].Text != "hello @Bob" {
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

func TestType102ContentCreatesForwardMetadata(t *testing.T) {
	q := newMockQQ(t)
	b := newTestBridge(t, q, "RenderedForwardCopies=2")
	message := testMessage("formatted", "G1", renderedFixture)
	message.Type = 102
	q.push(t, "GROUP_MESSAGE_CREATE", message)
	got := received(t, b)
	forward := got.Extra[config.ExtraForward][0].(*config.MessageForward)
	if len(forward.Nodes) != 3 || got.Text != "[聊天记录]" || len(got.MentionParts) != 1 || got.MentionParts[0].Kind != config.MentionLiteral {
		t.Fatalf("formatted history leaked into live text/mention processing: %+v", got)
	}
}
