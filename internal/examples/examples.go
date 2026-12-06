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

// TiersRFQ and TiersQuotes are the second worked example: volume price breaks,
// customs duty, insurance, a clearance fee and a split award.
//
//go:embed rfq-tiers.yaml
var TiersRFQ []byte

//go:embed quotes-tiers.yaml
var TiersQuotes []byte
