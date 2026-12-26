// Package openresty holds the embedded data plane assets: the nginx
// configuration template and the Lua modules. The manager extracts them
// into the runtime directory at start and renders the template.
package openresty

import "embed"

// FS holds nginx.conf.tmpl and the lua/ tree.
//
//go:embed nginx.conf.tmpl lua
var FS embed.FS
