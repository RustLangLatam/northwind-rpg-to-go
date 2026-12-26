// Package screens embeds the platform-derived descriptor of the NW190D display file.
package screens

import _ "embed"

// Descriptor is the protojson of ScreenDescriptor, served unchanged by DescribeScreen.
//
//go:embed nw190r.descriptor.json
var Descriptor []byte
