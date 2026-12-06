package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gencodiv/open-docket/internal/examples"
	"github.com/gencodiv/open-docket/internal/model"
	"github.com/gencodiv/open-docket/internal/money"
)

// captureStdout runs fn with os.Stdout redirected to a pipe and returns the
// captured output together with fn's error. It is not parallel-safe; the tests
// in this file do not call t.Parallel.
func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	runErr := fn()
	w.Close()
	os.Stdout = old
	out, rerr := io.ReadAll(r)
	if rerr != nil {
		t.Fatal(rerr)
	}
	return string(out), runErr
}

// captureStderr is captureStdout for the rollup audit, which goes to stderr
// so stdout stays pipeable. It is not parallel-safe either.
func captureStderr(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	runErr := fn()
	w.Close()
	os.Stderr = old
	out, rerr := io.ReadAll(r)
	if rerr != nil {
		t.Fatal(rerr)
	}
	return string(out), runErr
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestExampleDoesNotOverwriteExistingFiles verifies the `example` command
// refuses to clobber a pre-existing destination file, leaves that file
// byte-for-byte untouched, and writes nothing else (no partial state).
func TestExampleDoesNotOverwriteExistingFiles(t *testing.T) {
	dir := t.TempDir()
	rfqPath := filepath.Join(dir, "rfq.yaml")
	orig := []byte("user data that must survive\n")
	writeFile(t, rfqPath, string(orig))

	if err := run([]string{"example", "--dir", dir}); err == nil {
		t.Fatal("expected error when a destination file already exists, got none")
	}

	got, err := os.ReadFile(rfqPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, orig) {
		t.Errorf("existing file was modified: got %q, want %q", got, orig)
	}
	for _, name := range []string{"quotes.yaml", "rates.yaml"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s should not exist after a refusal, but does", name)
		}
	}
}

// TestExampleRefusesSymlinkDestination verifies `example` does not write
// through a symlink planted at a destination path, and does not clobber the
// link target.
func TestExampleRefusesSymlinkDestination(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	writeFile(t, target, "keep me")
	if err := os.Symlink(target, filepath.Join(dir, "rfq.yaml")); err != nil {
		t.Fatal(err)
	}

	if err := run([]string{"example", "--dir", dir}); err == nil {
		t.Fatal("expected error when a destination path is a symlink, got none")
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "keep me" {
		t.Errorf("symlink target was clobbered: %q", got)
	}
	for _, name := range []string{"quotes.yaml", "rates.yaml"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s should not exist after a refusal, but does", name)
		}
	}
}

// TestExampleWritesToEmptyDirAndCompareHappyPath is the original happy path:
// `example` writes the three synthetic files into an empty directory and
// `compare` then ranks them with the expected winner.
func TestExampleWritesToEmptyDirAndCompareHappyPath(t *testing.T) {
	dir := t.TempDir()
	if err := run([]string{"example", "--dir", dir}); err != nil {
		t.Fatalf("example into empty dir failed: %v", err)
	}

	want := map[string][]byte{
		"rfq.yaml":    examples.RFQ,
		"quotes.yaml": examples.Quotes,
		"rates.yaml":  examples.Rates,
	}
	for name, content := range want {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("reading %s: %v", name, err)
		}
		if !bytes.Equal(got, content) {
			t.Errorf("%s content differs from the embedded example", name)
		}
	}

	out, err := captureStdout(t, func() error {
		return run([]string{"compare",
			"--rfq", filepath.Join(dir, "rfq.yaml"),
			"--quotes", filepath.Join(dir, "quotes.yaml"),
			"--rates", filepath.Join(dir, "rates.yaml"),
		})
	})
	if err != nil {
		t.Fatalf("compare failed: %v", err)
	}
	if !strings.Contains(out, "Best compliant quote: VoltWorks GmbH") {
		t.Errorf("compare output missing winner line:\n%s", out)
	}
}

// TestCompareRejectsTypoKeys verifies the installed CLI fails loudly on
// misspelled quote fields (moqq, pak) instead of silently using a default
// quantity.
func TestCompareRejectsTypoKeys(t *testing.T) {
	dir := t.TempDir()
	rfqPath := filepath.Join(dir, "rfq.yaml")
	writeFile(t, rfqPath, "id: RFQ-1\nbase_currency: USD\nitems:\n  - sku: A\n    quantity: 1\n")

	for _, tc := range []struct {
		name string
		key  string
	}{
		{"moqq", "moqq: 5"},
		{"pak", "pak: 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			quotesPath := filepath.Join(dir, "quotes.yaml")
			writeFile(t, quotesPath, "quotes:\n  - supplier: Acme\n    currency: USD\n    freight: \"0\"\n    items:\n      - sku: A\n        unit_price: \"1.00\"\n        "+tc.key+"\n")

			_, err := captureStdout(t, func() error {
				return run([]string{"compare", "--rfq", rfqPath, "--quotes", quotesPath})
			})
			if err == nil {
				t.Fatalf("expected error for typo key %q, got none", tc.key)
			}
			if !strings.Contains(err.Error(), tc.name) {
				t.Errorf("error %q does not mention the typo key %q", err, tc.name)
			}
		})
	}
}

func TestCompareRateAliases(t *testing.T) {
	dir := t.TempDir()
	rfq := filepath.Join(dir, "rfq.yaml")
	quotes := filepath.Join(dir, "quotes.yaml")
	rates := filepath.Join(dir, "rates.yaml")
	writeFile(t, rfq, string(examples.RFQ))
	writeFile(t, quotes, string(examples.Quotes))
	args := []string{"compare", "--rfq", rfq, "--quotes", quotes, "--rates", rates}
	writeFile(t, rates, "rates: {EUR: '1', ' eur ': '2'}")
	if err := run(args); err == nil || !strings.Contains(err.Error(), "duplicate rate for EUR") {
		t.Fatalf("expected duplicate EUR rate error, got %v", err)
	}
	writeFile(t, rates, "rates: {eur: '1'}")
	out, err := captureStdout(t, func() error { return run(args) })
	if err != nil || !strings.Contains(out, "17404.00") {
		t.Fatalf("expected lowercase override to give USD 17404.00, got %q (%v)", out, err)
	}
}

func TestCompareRejectsSecondQuotesDocument(t *testing.T) {
	dir := t.TempDir()
	rfq := filepath.Join(dir, "rfq.yaml")
	quotes := filepath.Join(dir, "quotes.yaml")
	writeFile(t, rfq, string(examples.RFQ))
	writeFile(t, quotes, string(examples.Quotes)+"\n---\n"+string(examples.Quotes))
	out, err := captureStdout(t, func() error { return run([]string{"compare", "--rfq", rfq, "--quotes", quotes}) })
	if err == nil || !strings.Contains(err.Error(), "one YAML document") || out != "" {
		t.Fatalf("expected rejection before ranking, got %q (%v)", out, err)
	}
}

// TestCompareSplitFlagAddsAward verifies --split adds the multi-supplier award
// to every output format, and that omitting it leaves the output unchanged.
func TestCompareSplitFlagAddsAward(t *testing.T) {
	dir := t.TempDir()
	rfq := filepath.Join(dir, "rfq.yaml")
	quotes := filepath.Join(dir, "quotes.yaml")
	ratesPath := filepath.Join(dir, "rates.yaml")
	writeFile(t, rfq, string(examples.TiersRFQ))
	writeFile(t, quotes, string(examples.TiersQuotes))
	writeFile(t, ratesPath, string(examples.Rates))
	base := []string{"compare", "--rfq", rfq, "--quotes", quotes, "--rates", ratesPath}

	plain, err := captureStdout(t, func() error { return run(base) })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain, "Split award") {
		t.Errorf("output without --split should not contain a split award:\n%s", plain)
	}

	for _, tc := range []struct {
		format string
		want   []string
	}{
		{"table", []string{"Split award", "17722.30", "317.75", "Recommendation:"}},
		{"json", []string{`"split"`, `"savings": "317.75"`, `"recommended": "split"`}},
		{"csv", []string{"split_recommended", "split_total_landed_cost", "split,17722.30,317.75"}},
	} {
		t.Run(tc.format, func(t *testing.T) {
			args := append(append([]string{}, base...), "--split", "--format", tc.format)
			out, err := captureStdout(t, func() error { return run(args) })
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("%s output missing %q:\n%s", tc.format, want, out)
				}
			}
		})
	}
}

// TestExampleVariantTiers verifies the second worked example can be written and
// compared through the public CLI.
func TestExampleVariantTiers(t *testing.T) {
	dir := t.TempDir()
	if err := run([]string{"example", "--dir", dir, "--variant", "tiers"}); err != nil {
		t.Fatalf("example --variant tiers failed: %v", err)
	}
	want := map[string][]byte{
		"rfq.yaml":    examples.TiersRFQ,
		"quotes.yaml": examples.TiersQuotes,
		"rates.yaml":  examples.Rates,
	}
	for name, content := range want {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("reading %s: %v", name, err)
		}
		if !bytes.Equal(got, content) {
			t.Errorf("%s content differs from the embedded example", name)
		}
	}

	out, err := captureStdout(t, func() error {
		return run([]string{"compare",
			"--rfq", filepath.Join(dir, "rfq.yaml"),
			"--quotes", filepath.Join(dir, "quotes.yaml"),
			"--rates", filepath.Join(dir, "rates.yaml"),
			"--split",
		})
	})
	if err != nil {
		t.Fatalf("compare failed: %v", err)
	}
	for _, want := range []string{
		"Best compliant quote: Shenzhen Precision (18040.05 USD landed cost)",
		"Optimal split award:    17722.30 USD",
		"Savings vs best single: 317.75 USD",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("compare output missing %q:\n%s", want, out)
		}
	}
}

// TestExampleRejectsUnknownVariant verifies a bad --variant fails loudly.
func TestExampleRejectsUnknownVariant(t *testing.T) {
	dir := t.TempDir()
	err := run([]string{"example", "--dir", dir, "--variant", "nope"})
	if err == nil {
		t.Fatal("expected error for unknown variant, got none")
	}
	if !strings.Contains(err.Error(), "unknown variant") {
		t.Errorf("error %q does not mention the unknown variant", err)
	}
}

// sensCLIFiles writes the hand-checked sensitivity pair used by the CLI tests:
//
//	Acme   EUR 10 x 10.00 + 100 freight = 200.00 EUR -> 216.00 USD
//	Boreal USD 10 x 21.00              = 210.00 USD (winner)
//
// EUR break-even: 1.05 USD (35/36 of 1.08), shift -2.7778%.
func sensCLIFiles(t *testing.T) (rfq, quotes string) {
	t.Helper()
	dir := t.TempDir()
	rfq = filepath.Join(dir, "rfq.yaml")
	quotes = filepath.Join(dir, "quotes.yaml")
	writeFile(t, rfq, "id: R\nbase_currency: USD\nitems:\n  - sku: X\n    quantity: 10\n")
	writeFile(t, quotes, "quotes:\n"+
		"  - supplier: Acme\n    currency: EUR\n    freight: \"100\"\n    items:\n"+
		"      - sku: X\n        unit_price: \"10.00\"\n"+
		"  - supplier: Boreal\n    currency: USD\n    freight: \"0\"\n    items:\n"+
		"      - sku: X\n        unit_price: \"21.00\"\n")
	return rfq, quotes
}

// TestCompareSensitivityFlagAddsReport verifies --sensitivity adds the report
// to every output format, and that omitting it leaves the output unchanged.
func TestCompareSensitivityFlagAddsReport(t *testing.T) {
	rfq, quotes := sensCLIFiles(t)
	base := []string{"compare", "--rfq", rfq, "--quotes", quotes}

	plain, err := captureStdout(t, func() error { return run(base) })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain, "sensitivity") {
		t.Errorf("output without --sensitivity should not contain a sensitivity report:\n%s", plain)
	}

	for _, tc := range []struct {
		format string
		want   []string
	}{
		{"table", []string{"FX & freight sensitivity", "1.0500", "weaken", "174.96", "261.36"}},
		{"json", []string{`"sensitivity"`, `"break_even_rate": "1.05"`, `"shift_pct": "-2.777778"`}},
		{"csv", []string{"break_even_currency", "break_even_rate", "1.0500", "'-2.7778"}},
	} {
		t.Run(tc.format, func(t *testing.T) {
			args := append(append([]string{}, base...), "--sensitivity", "--format", tc.format)
			out, err := captureStdout(t, func() error { return run(args) })
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("%s output missing %q:\n%s", tc.format, want, out)
				}
			}
		})
	}
}

// TestCompareSensitivityShockFlagsRequireSensitivity verifies a shock flag
// without --sensitivity is rejected rather than silently ignored.
func TestCompareSensitivityShockFlagsRequireSensitivity(t *testing.T) {
	rfq, quotes := sensCLIFiles(t)
	for _, flag := range []string{"--fx-shock-pct", "--freight-shock-pct"} {
		err := run([]string{"compare", "--rfq", rfq, "--quotes", quotes, flag, "15"})
		if err == nil || !strings.Contains(err.Error(), "requires --sensitivity") {
			t.Errorf("%s without --sensitivity: got %v, want a requires---sensitivity error", flag, err)
		}
	}
}

// TestCompareSensitivityRejectsBadShock verifies nonsense shock percentages
// fail loudly at the CLI boundary.
func TestCompareSensitivityRejectsBadShock(t *testing.T) {
	rfq, quotes := sensCLIFiles(t)
	for _, tc := range []struct{ value, want string }{
		{"101", "between 0 and 100"},
		{"-5", "invalid amount"},
		{"abc", "invalid amount"},
	} {
		err := run([]string{"compare", "--rfq", rfq, "--quotes", quotes, "--sensitivity", "--fx-shock-pct", tc.value})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("fx shock %q: got %v, want an error mentioning %q", tc.value, err, tc.want)
		}
	}
}

// TestCompareSensitivityZeroShocksCollapseToBaseline verifies a zero shock is
// accepted and prices every scenario at the baseline.
func TestCompareSensitivityZeroShocksCollapseToBaseline(t *testing.T) {
	rfq, quotes := sensCLIFiles(t)
	out, err := captureStdout(t, func() error {
		return run([]string{"compare", "--rfq", rfq, "--quotes", quotes,
			"--sensitivity", "--fx-shock-pct", "0", "--freight-shock-pct", "0"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "FX ±0%, freight ±0%") {
		t.Errorf("output missing the zero-shock heading:\n%s", out)
	}
	if strings.Contains(out, "yes") {
		t.Errorf("no scenario may change the winner at zero shock:\n%s", out)
	}
}

// TestExampleVariantBOMAndRollupChain is the full apparel workflow through the
// public CLI: example --variant bom, bom-to-rfq, then compare --split
// --sensitivity. Every asserted number is derived by hand in the example file
// headers and README:
//
//	rollup: fabric 622.08 kg -> 623, rib 378 m, labels 800 pcs, zippers 510 pcs
//	EuroFabric 3600.00 EUR = 3888.00 USD; USATrim 3780.00 USD (winner)
//	split {EuroFabric, USATrim} = 3748.14, savings 31.86
//	EUR break-even 1.0500 USD, shift -2.7778%, weaken
func TestExampleVariantBOMAndRollupChain(t *testing.T) {
	dir := t.TempDir()
	if err := run([]string{"example", "--dir", dir, "--variant", "bom"}); err != nil {
		t.Fatalf("example --variant bom failed: %v", err)
	}
	want := map[string][]byte{
		"bom.yaml":    examples.BOM,
		"quotes.yaml": examples.BOMQuotes,
		"rates.yaml":  examples.Rates,
	}
	for name, content := range want {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("reading %s: %v", name, err)
		}
		if !bytes.Equal(got, content) {
			t.Errorf("%s content differs from the embedded example", name)
		}
	}

	rfqPath := filepath.Join(dir, "rfq.yaml")
	out, err := captureStdout(t, func() error {
		return run([]string{"bom-to-rfq", "--bom", filepath.Join(dir, "bom.yaml"), "--out", rfqPath})
	})
	if err != nil {
		t.Fatalf("bom-to-rfq failed: %v", err)
	}
	if !strings.Contains(out, "wrote "+rfqPath) {
		t.Errorf("bom-to-rfq output = %q, want the wrote line", out)
	}

	// The generated RFQ must load through the same strict loader compare uses.
	rfq, err := model.LoadRFQ(rfqPath)
	if err != nil {
		t.Fatalf("generated RFQ does not load: %v", err)
	}
	wantQty := map[string]int64{"FABRIC-FLEECE-320": 623, "LABEL-WOVEN": 800, "RIB-CUFF": 378, "ZIPPER": 510}
	if len(rfq.Items) != len(wantQty) {
		t.Fatalf("generated RFQ has %d items, want %d", len(rfq.Items), len(wantQty))
	}
	for _, it := range rfq.Items {
		if wantQty[it.SKU] != int64(it.Quantity) {
			t.Errorf("generated %s quantity = %d, want %d", it.SKU, it.Quantity, wantQty[it.SKU])
		}
	}

	args := []string{"compare", "--rfq", rfqPath,
		"--quotes", filepath.Join(dir, "quotes.yaml"),
		"--rates", filepath.Join(dir, "rates.yaml"),
		"--split", "--sensitivity"}
	out, err = captureStdout(t, func() error { return run(args) })
	if err != nil {
		t.Fatalf("compare failed: %v", err)
	}
	for _, want := range []string{
		"Best compliant quote: USATrim (3780.00 USD landed cost)",
		"Optimal split award:    3748.14 USD",
		"Savings vs best single: 31.86 USD",
		"EuroFabric ties USATrim at 1 EUR = 1.0500 USD (rate ×0.972222, shift -2.7778%, weaken)",
		"3469.07", "4313.63",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("compare output missing %q:\n%s", want, out)
		}
	}

	for _, tc := range []struct {
		format string
		want   []string
	}{
		{"json", []string{`"break_even_rate": "1.05"`, `"savings": "31.86"`}},
		{"csv", []string{"break_even_currency", "1.0500", "'-2.7778", "split,3748.14,31.86"}},
	} {
		t.Run(tc.format, func(t *testing.T) {
			args := append(append([]string{}, args...), "--format", tc.format)
			out, err := captureStdout(t, func() error { return run(args) })
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("%s output missing %q:\n%s", tc.format, want, out)
				}
			}
		})
	}
}

// TestBOMToRFQStdoutIsPureYAML verifies the default output is the RFQ document
// alone, so it can be redirected straight into a file.
func TestBOMToRFQStdoutIsPureYAML(t *testing.T) {
	dir := t.TempDir()
	if err := run([]string{"example", "--dir", dir, "--variant", "bom"}); err != nil {
		t.Fatal(err)
	}
	out, err := captureStdout(t, func() error {
		return run([]string{"bom-to-rfq", "--bom", filepath.Join(dir, "bom.yaml")})
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "piped.yaml")
	writeFile(t, path, out)
	rfq, err := model.LoadRFQ(path)
	if err != nil {
		t.Fatalf("stdout is not a loadable RFQ: %v\n%s", err, out)
	}
	if rfq.ID != "BOM-2026-001" || len(rfq.Items) != 4 {
		t.Errorf("piped RFQ = %q with %d items, want BOM-2026-001 with 4", rfq.ID, len(rfq.Items))
	}
}

// TestBOMToRFQRejectsBadInput verifies the command fails loudly on a missing
// flag and on a misspelled BOM key.
func TestBOMToRFQRejectsBadInput(t *testing.T) {
	if err := run([]string{"bom-to-rfq"}); err == nil || !strings.Contains(err.Error(), "requires --bom") {
		t.Errorf("missing --bom: got %v", err)
	}
	dir := t.TempDir()
	bomPath := filepath.Join(dir, "bom.yaml")
	writeFile(t, bomPath, "id: B\nbase_currency: USD\ngarments:\n  - sku: G\n    quantity: 1\n    components:\n      - sku: C\n        unit: m\n        per_unitt: \"1\"\n")
	err := run([]string{"bom-to-rfq", "--bom", bomPath})
	if err == nil || !strings.Contains(err.Error(), "per_unitt") {
		t.Errorf("typo key: got %v, want an error mentioning per_unitt", err)
	}
}

// TestCompareRejectsOmittedTierMinQty verifies the CLI surfaces an omitted
// tier min_qty as a validation error. main turns any error from run into exit
// status 2, so this is the exit-2 path.
func TestCompareRejectsOmittedTierMinQty(t *testing.T) {
	dir := t.TempDir()
	rfqPath := filepath.Join(dir, "rfq.yaml")
	quotesPath := filepath.Join(dir, "quotes.yaml")
	writeFile(t, rfqPath, "id: R\nbase_currency: USD\nitems:\n  - sku: X\n    quantity: 10\n")
	writeFile(t, quotesPath,
		"quotes:\n  - supplier: A\n    currency: USD\n    freight: \"0\"\n    items:\n"+
			"      - sku: X\n        tiers:\n          - unit_price: \"1.00\"\n")

	err := run([]string{"compare", "--rfq", rfqPath, "--quotes", quotesPath})
	if err == nil {
		t.Fatal("expected a validation error for an omitted tier min_qty, got none")
	}
	if !strings.Contains(err.Error(), "missing min_qty") {
		t.Errorf("error %q does not mention the missing min_qty", err)
	}
}

// TestBOMToRFQAuditKeepsFractionVisible is the regression for the misleading
// ceiling audit: a demand of 1.0000001 kg orders 2 kg, and six-decimal
// rounding must not print it as "1 kg -> 2" (or 1.9999999 as "2 kg -> 2").
// The printed demand keeps its fraction and stays strictly below the order.
func TestBOMToRFQAuditKeepsFractionVisible(t *testing.T) {
	for _, tc := range []struct {
		perUnit, wantDemand string
		wantQty             string
	}{
		{"1.0000001", "1.0000001 kg", "-> 2"},
		{"1.23456789", "1.23456789 kg", "-> 2"},
		{"1.9999999", "1.9999999 kg", "-> 2"},
		{"0.0000001", "0.0000001 kg", "-> 1"},
		{"12", "12 kg", "-> 12"},
	} {
		t.Run(tc.perUnit, func(t *testing.T) {
			dir := t.TempDir()
			bomPath := filepath.Join(dir, "bom.yaml")
			writeFile(t, bomPath, "id: B\nbase_currency: USD\ngarments:\n  - sku: G\n    quantity: 1\n    components:\n"+
				"      - sku: C\n        unit: kg\n        per_unit: \""+tc.perUnit+"\"\n        wastage_pct: \"0\"\n")
			var stderr string
			_, err := captureStdout(t, func() error {
				var runErr error
				stderr, runErr = captureStderr(t, func() error {
					return run([]string{"bom-to-rfq", "--bom", bomPath, "--out", filepath.Join(dir, "rfq.yaml")})
				})
				return runErr
			})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(stderr, tc.wantDemand) || !strings.Contains(stderr, tc.wantQty) {
				t.Errorf("audit = %q, want demand %q and order %q", stderr, tc.wantDemand, tc.wantQty)
			}
		})
	}
}

// TestDemandTextFallsBackToExactFraction checks the audit never hides a
// fraction: a demand with more than 60 decimal places prints as its exact
// rational rather than a rounded integer beside the ceiling.
func TestDemandTextFallsBackToExactFraction(t *testing.T) {
	demand, err := money.Parse("1." + strings.Repeat("0", 60) + "1")
	if err != nil {
		t.Fatal(err)
	}
	got := demandText(demand, 2)
	if got != demand.Rat().RatString() {
		t.Errorf("demandText = %q, want the exact fraction %q", got, demand.Rat().RatString())
	}
	if strings.Contains(got, ".") {
		t.Errorf("fraction fallback must not be a decimal: %q", got)
	}
}

// TestBOMToRFQAuditPrintsExactRepeatingFraction checks that a non-terminating
// rational demand (here 0.1 kg / (1.2 m x 0.25 kg/m^2) = 1/3 m) prints as the
// exact reduced fraction "1/3" rather than a rounded "0.333333".
func TestBOMToRFQAuditPrintsExactRepeatingFraction(t *testing.T) {
	dir := t.TempDir()
	bomPath := filepath.Join(dir, "bom.yaml")
	writeFile(t, bomPath, `id: B
base_currency: USD
garments:
  - sku: G
    quantity: 1
    components:
      - sku: FAB
        unit: m
        wastage_pct: "0"
        fabric:
          gsm: "250"
          width_mm: "1200"
          consumption_kg: "0.1"
`)
	var stderr string
	_, err := captureStdout(t, func() error {
		var runErr error
		stderr, runErr = captureStderr(t, func() error {
			return run([]string{"bom-to-rfq", "--bom", bomPath, "--out", filepath.Join(dir, "rfq.yaml")})
		})
		return runErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr, " 1/3 m") || !strings.Contains(stderr, "-> 1") {
		t.Errorf("audit = %q, want exact 1/3 m -> 1", stderr)
	}
	if strings.Contains(stderr, "0.333333") {
		t.Errorf("audit must not round 1/3 to 0.333333:\n%s", stderr)
	}
}

// TestBOMToRFQRejectsOmittedWastage verifies an omitted wastage_pct is a
// validation error at the CLI boundary. main turns any error from run into
// exit status 2, so this is the exit-2 path; an explicit "0" stays valid.
func TestBOMToRFQRejectsOmittedWastage(t *testing.T) {
	dir := t.TempDir()
	bomPath := filepath.Join(dir, "bom.yaml")
	writeFile(t, bomPath, "id: B\nbase_currency: USD\ngarments:\n  - sku: G\n    quantity: 1\n    components:\n"+
		"      - sku: C\n        unit: kg\n        per_unit: \"1\"\n")
	err := run([]string{"bom-to-rfq", "--bom", bomPath})
	if err == nil || !strings.Contains(err.Error(), "wastage_pct") {
		t.Errorf("omitted wastage_pct: got %v, want an error mentioning wastage_pct", err)
	}
}

// TestCompareSensitivityBaseEURRateUnit checks the printed break-even unit
// through the public CLI with --base EUR: a USD shock must be quoted in EUR,
// never as "1 USD = ... USD".
//
//	Acme USD 10 x 21.60 = 216.00 USD = 200.00 EUR; Boreal EUR 190.00 (winner).
//	k = 0.95, so 1 USD = 0.95/1.08 = 0.8796 EUR at the crossing.
func TestCompareSensitivityBaseEURRateUnit(t *testing.T) {
	dir := t.TempDir()
	rfq := filepath.Join(dir, "rfq.yaml")
	quotes := filepath.Join(dir, "quotes.yaml")
	writeFile(t, rfq, "id: R\nbase_currency: USD\nitems:\n  - sku: X\n    quantity: 10\n")
	writeFile(t, quotes, "quotes:\n"+
		"  - supplier: Acme\n    currency: USD\n    freight: \"0\"\n    items:\n"+
		"      - sku: X\n        unit_price: \"21.60\"\n"+
		"  - supplier: Boreal\n    currency: EUR\n    freight: \"0\"\n    items:\n"+
		"      - sku: X\n        unit_price: \"19.00\"\n")
	out, err := captureStdout(t, func() error {
		return run([]string{"compare", "--rfq", rfq, "--quotes", quotes, "--base", "EUR", "--sensitivity"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Acme ties Boreal at 1 USD = 0.8796 EUR (rate ×0.95, shift -5.0000%, weaken)") {
		t.Errorf("output missing the EUR-quoted break-even line:\n%s", out)
	}
	if strings.Contains(out, "1 USD = 0.9500 USD") {
		t.Errorf("output must not print a USD rate labelled USD:\n%s", out)
	}
}
