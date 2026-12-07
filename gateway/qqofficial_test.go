//go:build !noqqofficial && !noirc

package gateway

import (
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
)

func TestQQOfficialReplyMapping(t *testing.T) {
	router := maketestRouter([]byte(`[irc.local]
Server="localhost:6667"
[qqofficial.qq]
AppID="app"
AppSecret="secret"
[[gateway]]
name="test"
enable=true
[[gateway.inout]]
account="irc.local"
channel="#qq"
[[gateway.inout]]
account="qqofficial.qq"
channel="G1"
[[gateway.inout]]
account="qqofficial.qq"
channel="G2"
`))
	gw := router.Gateways["test"]
	irc, qq := gw.Bridges["irc.local"], gw.Bridges["qqofficial.qq"]
	ircChannel, qq1, qq2 := gw.Channels["#qqirc.local"], gw.Channels["G1qqofficial.qq"], gw.Channels["G2qqofficial.qq"]
	original := config.Message{Protocol: "qqofficial", Account: qq.Account, Channel: "G1", ID: "M1", Username: "Alice", Text: "original"}
	gw.rememberReply(&original, []*BrMsgID{{br: irc, ID: "irc wire-1", ChannelID: ircChannel.ID}})
	source := config.Message{Protocol: "irc", Account: irc.Account, Channel: "#qq", ParentID: "wire-1"}
	message := source
	gw.prepareReply(&source, &message, qq, qq1)
	if message.ParentID != "M1" || message.Quote == nil || message.Quote.Text != "original" {
		t.Fatalf("official source endpoint not recovered: %+v", message)
	}
	gw.prepareReply(&source, &message, qq, qq2)
	if message.ParentID != config.ParentIDNotFound {
		t.Fatalf("official reply crossed groups: %+v", message)
	}
}
