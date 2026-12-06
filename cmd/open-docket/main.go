// Command open-docket is an offline B2B RFQ comparison CLI.
//
// It reads a buyer's request for quotation and a set of supplier quotes, then
// ranks the quotes by landed cost in a single base currency, taking pack size,
// minimum order quantity, freight and explicit per-quote currency into
// account.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/gencodiv/open-docket/internal/bom"
	"github.com/gencodiv/open-docket/internal/calc"
	"github.com/gencodiv/open-docket/internal/examples"
	"github.com/gencodiv/open-docket/internal/model"
	"github.com/gencodiv/open-docket/internal/money"
	"github.com/gencodiv/open-docket/internal/rates"
	"github.com/gencodiv/open-docket/internal/render"
)

const version = "0.1.0"

const usageText = `open-docket — offline B2B RFQ comparison

Usage:
  open-docket compare --rfq <rfq.yaml> --quotes <quotes.yaml> [flags]
  open-docket bom-to-rfq --bom <bom.yaml> [--out <rfq.yaml>]
  open-docket example [--dir <dir>] [--variant legacy|tiers|bom]
  open-docket rates
  open-docket version

Commands:
  compare     Rank supplier quotes by landed cost (packs, MOQ, freight, currency).
  bom-to-rfq  Roll a garment bill of materials up to a component RFQ.
  example     Write a synthetic worked example (legacy, tiers or bom variant).
  rates       Print the built-in offline exchange-rate snapshot.
  version     Print the version.
compare flags:
  --rfq       Path to the RFQ YAML (required).
  --quotes    Path to the quotes YAML (required).
  --rates     Optional exchange-rate override YAML.
  --base      Optional base currency (default: the RFQ base_currency).
  --format    Output format: table (default), json, or csv.
  --verbose   Show a per-item breakdown in table output.
  --split     Also derive a multi-supplier split award (exact up to 12 suppliers, heuristic above).
  --sensitivity  Also report FX and freight sensitivity (envelope, scenarios, break-even).
  --fx-shock-pct      FX shock percentage for --sensitivity, 0-100 (default 10).
  --freight-shock-pct Freight shock percentage for --sensitivity, 0-100 (default 20).
bom-to-rfq flags:
  --bom       Path to the BOM YAML (required).
  --out       Optional path for the generated RFQ YAML (default: stdout).

Run "open-docket compare --help" for full flag help.
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "open-docket: %v\n", err)
		os.Exit(2)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		fmt.Print(usageText)
		return nil
	}
	switch args[0] {
	case "compare":
		return runCompare(args[1:])
	case "bom-to-rfq":
		return runBOMToRFQ(args[1:])
	case "example":
		return runExample(args[1:])
	case "rates":
		return runRates()
	case "version", "--version", "-v":
		fmt.Printf("open-docket %s\n", version)
		return nil
	case "help", "--help", "-h":
		fmt.Print(usageText)
		return nil
	default:
		return fmt.Errorf("unknown command %q\n\n%s", args[0], usageText)
	}
}

func runCompare(args []string) error {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	rfqPath := fs.String("rfq", "", "path to RFQ YAML")
	quotesPath := fs.String("quotes", "", "path to quotes YAML")
	ratesPath := fs.String("rates", "", "optional exchange-rate override YAML")
	base := fs.String("base", "", "optional base currency override")
	format := fs.String("format", "table", "output format: table, json, csv")
	verbose := fs.Bool("verbose", false, "show per-item breakdown in table output")
	split := fs.Bool("split", false, "also derive a multi-supplier split award (exact up to 12 suppliers, heuristic above)")
	sensitivity := fs.Bool("sensitivity", false, "also report FX and freight sensitivity (envelope, scenarios, break-even)")
	fxShock := fs.String("fx-shock-pct", "10", "FX shock percentage for --sensitivity, 0-100")
	freightShock := fs.String("freight-shock-pct", "20", "freight shock percentage for --sensitivity, 0-100")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *rfqPath == "" || *quotesPath == "" {
		return fmt.Errorf("compare requires --rfq and --quotes")
	}
	if !*sensitivity {
		for _, name := range []string{"fx-shock-pct", "freight-shock-pct"} {
			set := false
			fs.Visit(func(f *flag.Flag) {
				if f.Name == name {
					set = true
				}
			})
			if set {
				return fmt.Errorf("--%s requires --sensitivity", name)
			}
		}
	}

	rfq, err := model.LoadRFQ(*rfqPath)
	if err != nil {
		return err
	}
	quotes, err := model.LoadQuotes(*quotesPath)
	if err != nil {
		return err
	}

	rt := rates.Builtin()
	if *ratesPath != "" {
		if rt, err = model.LoadRates(*ratesPath, rt); err != nil {
			return err
		}
	}
	if *base != "" {
		rfq.BaseCurrency = rates.Normalize(*base)
	}

	opts := calc.PriceOptions{Split: *split}
	if *sensitivity {
		fx, err := money.Parse(*fxShock)
		if err != nil {
			return fmt.Errorf("--fx-shock-pct: %w", err)
		}
		fr, err := money.Parse(*freightShock)
		if err != nil {
			return fmt.Errorf("--freight-shock-pct: %w", err)
		}
		opts.Sensitivity = &calc.SensitivityOptions{FXShockPct: fx, FreightShockPct: fr}
	}
	res, err := calc.CompareWithOptions(rfq, quotes, rt, opts)
	if err != nil {
		return err
	}

	switch *format {
	case "table":
		fmt.Print(render.Table(res, *verbose))
	case "json":
		b, err := render.JSON(res)
		if err != nil {
			return err
		}
		fmt.Println(string(b))
	case "csv":
		b, err := render.CSV(res)
		if err != nil {
			return err
		}
		fmt.Print(string(b))
	default:
		return fmt.Errorf("unknown format %q (want table, json or csv)", *format)
	}
	return nil
}

// runBOMToRFQ rolls a garment bill of materials up to a component RFQ.
//
// The generated RFQ YAML goes to stdout, or to --out when given. The rollup
// audit — exact demand versus the whole-unit order quantity — always goes to
// stderr, so stdout stays pipeable into a file or another command.
func runBOMToRFQ(args []string) error {
	fs := flag.NewFlagSet("bom-to-rfq", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	bomPath := fs.String("bom", "", "path to BOM YAML")
	out := fs.String("out", "", "optional path for the generated RFQ YAML (default: stdout)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *bomPath == "" {
		return fmt.Errorf("bom-to-rfq requires --bom")
	}

	b, err := model.LoadBOM(*bomPath)
	if err != nil {
		return err
	}
	rfq, rollup, err := bom.Rollup(b)
	if err != nil {
		return err
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(rfq); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}

	if *out != "" {
		if err := os.WriteFile(*out, buf.Bytes(), 0o644); err != nil {
			return err
		}
		fmt.Printf("wrote %s\n", *out)
	} else {
		if _, err := os.Stdout.Write(buf.Bytes()); err != nil {
			return err
		}
	}

	fmt.Fprintln(os.Stderr, "Component rollup (exact demand -> order quantity, rounded up):")
	for _, c := range rollup {
		fmt.Fprintf(os.Stderr, "  %-18s %14s %-4s -> %d\n", c.SKU, demandText(c.Demand, c.OrderQty), c.Unit, c.OrderQty)
	}
	return nil
}

// demandText formats the exact demand for the rollup audit without rounding.
// A terminating rational whose decimal expansion fits within 60 decimal places
// prints as its exact trimmed decimal; a repeating rational (such as 1/3) or
// one needing more than 60 decimals prints as its exact reduced fraction (p/q).
func demandText(demand money.Amount, _ int64) string {
	r := demand.Rat()
	if r.IsInt() {
		return r.Num().String()
	}
	if d, ok := exactDecimalPlaces(r.Denom(), 60); ok {
		return demand.Trimmed(d)
	}
	return r.RatString()
}

// exactDecimalPlaces returns the exact number of fractional decimal places
// needed to write p/denom (in lowest terms) without rounding, or (0, false)
// when denom has a prime factor other than 2 or 5 (non-terminating decimal)
// or needs more than maxDecimals places.
func exactDecimalPlaces(denom *big.Int, maxDecimals int) (int, bool) {
	q := new(big.Int).Set(denom)
	two := big.NewInt(2)
	five := big.NewInt(5)
	zero := new(big.Int)
	rem := new(big.Int)

	c2 := 0
	for {
		q2, r := new(big.Int).QuoRem(q, two, rem)
		if r.Cmp(zero) != 0 {
			break
		}
		q = q2
		c2++
		if c2 > maxDecimals {
			return 0, false
		}
	}
	c5 := 0
	for {
		q5, r := new(big.Int).QuoRem(q, five, rem)
		if r.Cmp(zero) != 0 {
			break
		}
		q = q5
		c5++
		if c5 > maxDecimals {
			return 0, false
		}
	}
	if q.Cmp(big.NewInt(1)) != 0 {
		return 0, false
	}
	if c2 > c5 {
		return c2, true
	}
	return c5, true
}

// exampleFile is one synthetic file written by the `example` command.
type exampleFile struct {
	name    string
	content []byte
}

// exampleVariants are the synthetic worked examples the `example` command can
// write. Each variant uses the same three file names, so the follow-up
// `compare` invocation is identical whichever variant was written.
var exampleVariants = map[string]func() []exampleFile{
	"legacy": legacyExampleFiles,
	"tiers":  tiersExampleFiles,
	"bom":    bomExampleFiles,
}

func legacyExampleFiles() []exampleFile {
	return []exampleFile{
		{"rfq.yaml", examples.RFQ},
		{"quotes.yaml", examples.Quotes},
		{"rates.yaml", examples.Rates},
	}
}

func tiersExampleFiles() []exampleFile {
	return []exampleFile{
		{"rfq.yaml", examples.TiersRFQ},
		{"quotes.yaml", examples.TiersQuotes},
		{"rates.yaml", examples.Rates},
	}
}

// bomExampleFiles writes the BOM itself rather than an RFQ: the RFQ is
// generated from it with bom-to-rfq, which is the workflow being demonstrated.
func bomExampleFiles() []exampleFile {
	return []exampleFile{
		{"bom.yaml", examples.BOM},
		{"quotes.yaml", examples.BOMQuotes},
		{"rates.yaml", examples.Rates},
	}
}

func runExample(args []string) error {
	fs := flag.NewFlagSet("example", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dir := fs.String("dir", ".", "directory to write the example files into")
	variant := fs.String("variant", "legacy", "worked example to write: legacy (flat prices), tiers (volume tiers, duty, insurance, split) or bom (garment BOM rollup, sensitivity)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	build, ok := exampleVariants[*variant]
	if !ok {
		return fmt.Errorf("unknown variant %q (want legacy, tiers or bom)", *variant)
	}
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		return err
	}
	if err := writeExampleFiles(*dir, build()); err != nil {
		return err
	}
	if *variant == "bom" {
		fmt.Println("\nNow run: open-docket bom-to-rfq --bom bom.yaml --out rfq.yaml")
		fmt.Println("Then:    open-docket compare --rfq rfq.yaml --quotes quotes.yaml --rates rates.yaml --split --sensitivity")
		return nil
	}
	fmt.Println("\nNow run: open-docket compare --rfq rfq.yaml --quotes quotes.yaml --rates rates.yaml")
	fmt.Println("Add --split to also derive a multi-supplier split award (exact up to 12 suppliers, heuristic above).")
	return nil
}

// writeExampleFiles writes the example files into dir without ever
// overwriting an existing path. It refuses to clobber regular files and
// symlinks alike, and it is safe against the check-then-act race by creating
// each file with O_EXCL. If any file cannot be written, the files already
// written by this invocation are removed so the destination is never left in
// a partially written state.
func writeExampleFiles(dir string, files []exampleFile) error {
	// Pre-flight: refuse to write over anything that already exists,
	// including symlinks (even dangling ones), so `example` can never
	// clobber user data or follow a link out of the destination directory.
	var existing []string
	for _, f := range files {
		path := filepath.Join(dir, f.name)
		if _, err := os.Lstat(path); err == nil {
			existing = append(existing, f.name)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	if len(existing) > 0 {
		return fmt.Errorf("refusing to overwrite existing file(s): %s", strings.Join(existing, ", "))
	}

	// Create each file atomically with O_EXCL. O_EXCL fails (rather than
	// truncating or following a link) if the path, or a symlink planted at
	// the path, appears between the check above and this create.
	var created []string
	cleanup := func() {
		for _, p := range created {
			os.Remove(p)
		}
	}
	for _, f := range files {
		path := filepath.Join(dir, f.name)
		fd, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			cleanup()
			return err
		}
		if _, err := fd.Write(f.content); err != nil {
			fd.Close()
			os.Remove(path)
			cleanup()
			return err
		}
		if err := fd.Close(); err != nil {
			os.Remove(path)
			cleanup()
			return err
		}
		created = append(created, path)
		fmt.Printf("wrote %s\n", path)
	}
	return nil
}

func runRates() error {
	rt := rates.Builtin()
	fmt.Printf("Built-in offline exchange-rate snapshot (%s)\n", rt.Date)
	fmt.Println("Value of one unit of each currency, in USD:")
	fmt.Println("  USD 1.0")
	for _, c := range []string{"EUR", "GBP", "CNY", "JPY", "CHF", "CAD", "AUD", "TRY", "INR"} {
		a, ok := rt.Rates[c]
		if !ok {
			continue
		}
		fmt.Printf("  %s %s\n", c, a.String(4))
	}
	fmt.Println("\nThese are illustrative reference values, not live market data.")
	fmt.Println("Pass --rates to `compare` with the rates that apply to your deal.")
	return nil
}
