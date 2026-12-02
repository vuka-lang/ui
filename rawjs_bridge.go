package ui

import (
	"encoding/json"

	"github.com/vuka-lang/ui/v2/internal/bridge"
)

func init() {
	bridge.RawJS = func(ops []byte) any { return rawCommands(json.RawMessage(ops)) }
}
