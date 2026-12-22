// Package specs embeds generated public specifications in the API binaries.
// The admin specification is available from the repository for operators.
package specs

import _ "embed"

//go:embed vod.openapi.json
var VOD string

//go:embed mps.openapi.json
var MPS string

//go:embed identity.openapi.json
var Identity string
