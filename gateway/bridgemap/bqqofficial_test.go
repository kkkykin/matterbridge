//go:build !noqqofficial && !noirc

package bridgemap_test

import (
	"io"
	"os"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/qqofficial"
	"github.com/matterbridge-org/matterbridge/gateway"
	"github.com/matterbridge-org/matterbridge/gateway/bridgemap"
	"github.com/sirupsen/logrus"
)

func TestQQOfficialConfiguration(t *testing.T) {
	data, err := os.ReadFile("../../docs/protocols/qq-official/matterbridge.example.toml")
	if err != nil {
		t.Fatal(err)
	}
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	cfg := config.NewConfigFromString(logger, data)
	router, err := gateway.NewRouter(logger, cfg, bridgemap.FullMap)
	if err != nil {
		t.Fatal(err)
	}
	account := router.Gateways["irc-qq"].Bridges["qqofficial.qq"]
	if _, ok := account.Bridger.(*qqofficial.Bridge); !ok || account.GetString("AppID") != "your-app-id" {
		t.Fatal("official bridge or dynamic configuration missing")
	}
	t.Setenv("MATTERBRIDGE_QQOFFICIAL_QQ_APPSECRET", "env-secret")
	if account.GetString("AppSecret") != "env-secret" {
		t.Fatal("AppSecret environment override failed")
	}
}
