package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gencodiv/open-docket/internal/examples"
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
