//go:build !noonebot && !noirc

package gateway

import (
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
)

func TestIRCDefaultFilterPreservesMultiline(t *testing.T) {
	router := maketestRouter([]byte(`[irc.local]
Server="localhost:6667"
[onebot.qq]
Server="ws://localhost:6700"
[[gateway]]
name="test"
enable=true
[[gateway.inout]]
account="irc.local"
channel="#qq"
[[gateway.inout]]
account="onebot.qq"
channel="123"
`))
	gw := router.Gateways["test"]
	source := config.Message{Protocol: "irc", Text: "\x0304,02第一行\x0f\n\n第三行\x01\x00\t\x7f"}
	message := source
	dropped, err := gw.modifyOutMessageTengo(&source, &message, gw.Bridges["onebot.qq"])
	if err != nil || dropped || message.Text != "第一行\n\n第三行" {
		t.Fatalf("default filter lost multiline or retained controls: %q, dropped=%t, error=%v", message.Text, dropped, err)
	}
}
