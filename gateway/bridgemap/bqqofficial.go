//go:build !noqqofficial

package bridgemap

import "github.com/matterbridge-org/matterbridge/bridge/qqofficial"

func init() { //nolint:gochecknoinits
	FullMap["qqofficial"] = qqofficial.New
}
