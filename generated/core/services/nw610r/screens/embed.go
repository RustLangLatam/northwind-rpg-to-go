// Package screens embeds the screen descriptor the platform derived from the DDS.
package screens

import _ "embed"

// Descriptor is the protojson of ScreenDescriptor served unchanged by DescribeScreen.
//
//go:embed nw610r.descriptor.json
var Descriptor []byte
