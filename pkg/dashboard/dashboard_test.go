package dashboard_test

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/dashboard"
)

// Every metric a panel asks for must be one the reference documents, and
// the reference is checked against what the gateway exports.
func TestMetricsAreDocumented(t *testing.T) {
	reference, readErr := os.ReadFile("../../docs/reference/metrics-and-settings.md")
	if readErr != nil {
		t.Fatal(readErr)
	}

	names := dashboard.Gateway().Metrics()
	if len(names) < 15 {
		t.Fatalf("the board reads only %d metrics", len(names))
	}

	for _, name := range names {
		base := name
		for _, suffix := range []string{"_bucket", "_sum", "_count"} {
			base = strings.TrimSuffix(base, suffix)
		}

		if !strings.Contains(string(reference), "`"+base+"`") {
			t.Errorf("%s is not in the reference of the metrics", name)
		}
	}
}

func TestGrafana(t *testing.T) {
	content, writeErr := dashboard.Grafana(dashboard.Gateway())
	if writeErr != nil {
		t.Fatal(writeErr)
	}

	var board struct {
		UID    string `json:"uid"`
		Panels []struct {
			ID      int    `json:"id"`
			Type    string `json:"type"`
			Title   string `json:"title"`
			GridPos struct{ H, W, X, Y int }
			Targets []map[string]any `json:"targets"`
			Panels  []map[string]any `json:"panels"`
		} `json:"panels"`
	}

	if decodeErr := json.Unmarshal(content, &board); decodeErr != nil {
		t.Fatal(decodeErr)
	}

	if board.UID != "aigw-gateway" {
		t.Errorf("uid = %q", board.UID)
	}

	seen := map[int]bool{}
	rows, collapsed := 0, 0

	for _, panel := range board.Panels {
		if seen[panel.ID] {
			t.Errorf("the id %d is used twice", panel.ID)
		}

		seen[panel.ID] = true

		if panel.GridPos.X+panel.GridPos.W > 24 {
			t.Errorf("%s is wider than the board", panel.Title)
		}

		switch {
		case panel.Type == "row":
			rows++
			collapsed += len(panel.Panels)
		case len(panel.Targets) == 0:
			t.Errorf("%s asks nothing", panel.Title)
		}
	}

	if rows != len(dashboard.Gateway().Rows) || collapsed == 0 {
		t.Errorf("rows = %d, panels in collapsed rows = %d", rows, collapsed)
	}

	// The data sources are variables, so that the file works in any Grafana.
	if bytes.Contains(content, []byte(`"uid": "prometheus"`)) {
		t.Error("a data source is named directly")
	}
}

// The file in deploy/dashboards is what people import and what the local
// stack shows. It must be what this version writes.
func TestCommittedFile(t *testing.T) {
	want, writeErr := dashboard.Grafana(dashboard.Gateway())
	if writeErr != nil {
		t.Fatal(writeErr)
	}

	got, readErr := os.ReadFile("../../deploy/dashboards/aigw-gateway.json")
	if readErr != nil {
		t.Fatal(readErr)
	}

	if !bytes.Equal(got, want) {
		t.Error("deploy/dashboards/aigw-gateway.json is out of date. Run `mise run dashboards`.")
	}
}
