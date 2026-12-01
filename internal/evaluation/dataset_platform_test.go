package evaluation

import (
	"context"
	"errors"
	"testing"

	"github.com/monoes/mono-agent/internal/connections"
	"github.com/monoes/mono-agent/internal/workflow"
)

// The dataset's connection goes to Google: another service's is refused before the sheet is read.
func TestSheetDatasetRefusesAnotherPlatformsConnection(t *testing.T) {
	old := readSheet
	reads := 0
	readSheet = func(context.Context, map[string]interface{}) ([]workflow.Item, error) { reads++; return nil, nil }
	t.Cleanup(func() { readSheet = old })
	ds := Dataset{Source: SourceGoogleSheets, CredentialID: "c", SpreadsheetID: "s"}
	resolve := func(platform string) CredentialResolver {
		return func(_ context.Context, _ string, cfg map[string]interface{}) map[string]interface{} {
			cfg["credential_platform"] = platform
			return cfg
		}
	}
	if _, err := ds.LoadRows(context.Background(), nil, "default", resolve("github")); !errors.Is(err, connections.ErrPlatformMismatch) || reads != 0 {
		t.Fatalf("err = %v, %d read(s)", err, reads)
	}
	if _, err := ds.LoadRows(context.Background(), nil, "default", resolve("google")); err != nil || reads != 1 {
		t.Fatalf("a google connection: %v, %d read(s)", err, reads)
	}
}
