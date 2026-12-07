package birc

import (
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
)

func TestQQOfficialMentionAndRelayedNick(t *testing.T) {
	b := replyTestBridge(t)
	b.SetBool("ReverseMention", true)
	b.SetString("BotMentionTarget", "alice")
	message := config.Message{Protocol: "qqofficial", Text: "@bot hi @Bob", MentionParts: []config.MentionPart{
		{Text: "@bot", Kind: config.MentionBot}, {Text: " hi @Bob", Kind: config.MentionText},
	}}
	b.prepareMentions(&message)
	if message.Text != "alice hi Bob" {
		t.Fatalf("official mentions not rendered: %q", message.Text)
	}
	nicks := newIRCNickMentions()
	nicks.remember(config.Message{Protocol: "qqofficial", Account: "qqofficial.qq", SourceChannel: "G1", Channel: "#qq", UserID: "OPENID", Username: "Alice/qqofficial"})
	message = config.Message{Channel: "#qq", Text: "Alice/qqofficial: hi"}
	nicks.mentions(&message)
	if len(message.MentionParts) != 3 || message.MentionParts[1].Account != "qqofficial.qq" || message.MentionParts[1].Channel != "G1" || message.MentionParts[1].UserID != "OPENID" {
		t.Fatalf("official member identity lost: %+v", message.MentionParts)
	}
}
