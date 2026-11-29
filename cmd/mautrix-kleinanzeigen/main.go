package main

import (
	"maunium.net/go/mautrix/bridgev2/matrix/mxmain"

	"github.com/bostrot/mautrix-kleinanzeigen/pkg/connector"
)

// Build metadata injected at link time via -X linker flags.
var (
	Tag       = "unknown"
	Commit    = "unknown"
	BuildTime = "unknown"
)

func main() {
	m := mxmain.BridgeMain{
		Name:        "mautrix-kleinanzeigen",
		Description: "A Matrix-Kleinanzeigen bridge",
		URL:         "https://github.com/bostrot/mautrix-kleinanzeigen",
		Version:     "0.1.0",
		Connector:   &connector.KleinanzeigenConnector{},
	}
	m.InitVersion(Tag, Commit, BuildTime)
	m.Run()
}
