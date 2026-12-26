// Package screens embeds the screen descriptor the platform derived from the DDS.
package screens

import _ "embed"

// Descriptor is nw500r.descriptor.json (protojson of ScreenDescriptor), served unchanged.
//
//go:embed nw500r.descriptor.json
var Descriptor []byte
