// Package examples embeds the synthetic worked-example files so the `example`
// command can write them to any directory without shipping a separate asset
// path or reaching for the network.
package examples

import _ "embed"

//go:embed rfq.yaml
var RFQ []byte

//go:embed quotes.yaml
var Quotes []byte

//go:embed rates.yaml
var Rates []byte
