package calc_test

import (
	"path/filepath"
	"testing"

	"github.com/gencodiv/open-docket/internal/calc"
	"github.com/gencodiv/open-docket/internal/model"
	"github.com/gencodiv/open-docket/internal/rates"
)

// TestExamplePipeline runs the committed example YAML files end to end and
// pins the expected outcome, so the worked example can never silently drift
// from the documented result.
func TestExamplePipeline(t *testing.T) {
	rfq, err := model.LoadRFQ(filepath.Join("..", "examples", "rfq.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	quotes, err := model.LoadQuotes(filepath.Join("..", "examples", "quotes.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	rt, err := model.LoadRates(filepath.Join("..", "examples", "rates.yaml"), rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}

	res, err := calc.Compare(rfq, quotes, rt)
	if err != nil {
		t.Fatal(err)
	}

	if res.Winner != "VoltWorks GmbH" {
		t.Errorf("winner = %q, want VoltWorks GmbH", res.Winner)
	}

	order := []string{"VoltWorks GmbH", "AmpNova Texas", "NovaCell Shenzhen"}
	if len(res.Quotes) != len(order) {
		t.Fatalf("got %d quotes, want %d", len(res.Quotes), len(order))
	}
	for i, want := range order {
		if res.Quotes[i].Supplier != want {
			t.Errorf("rank %d = %q, want %q", i+1, res.Quotes[i].Supplier, want)
		}
	}

	if got := res.Quotes[0].LandedCost.String(2); got != "18796.32" {
		t.Errorf("winner landed cost = %s, want 18796.32", got)
	}
	if got := res.Quotes[2].LandedCost.String(2); got != "24598.50" {
		t.Errorf("NovaCell landed cost = %s, want 24598.50", got)
	}
}
