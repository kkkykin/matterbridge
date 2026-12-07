//go:build noqqofficial

package bridgemap_test

import (
	"testing"

	"github.com/matterbridge-org/matterbridge/gateway/bridgemap"
)

func TestQQOfficialDisabled(t *testing.T) {
	if _, exists := bridgemap.FullMap["qqofficial"]; exists {
		t.Fatal("QQ official registered despite noqqofficial build tag")
	}
}
