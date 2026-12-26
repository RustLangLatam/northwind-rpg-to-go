// Package screens embeds the screen descriptor the platform derived from the DDS of
// NW300D. It is served unchanged by DescribeScreen.
package screens

import _ "embed"

// Descriptor is protojson of ScreenDescriptor.
//
//go:embed nw300r.descriptor.json
var Descriptor []byte
