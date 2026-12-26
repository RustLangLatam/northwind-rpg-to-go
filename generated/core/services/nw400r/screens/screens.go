// Package screens embeds the screen descriptor the platform derived from the DDS.
package screens

import _ "embed"

// Descriptor is screens/nw400r.descriptor.json: protojson of ScreenDescriptor, served unchanged.
//
//go:embed nw400r.descriptor.json
var Descriptor []byte
