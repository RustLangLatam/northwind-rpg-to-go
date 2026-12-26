// Package screens embeds the platform-derived descriptor of the NW100D display file.
package screens

import _ "embed"

// Descriptor is the protojson of ScreenDescriptor, served unchanged by DescribeScreen.
//
//go:embed nw100r.descriptor.json
var Descriptor []byte
