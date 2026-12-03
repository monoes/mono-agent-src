package browserjev

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/applications"
	"github.com/monoes/mono-agent/internal/applypark"
	"github.com/monoes/mono-agent/internal/testdb"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

// adopted is a driver on an open tab at url.
type adopted struct {
	*fakeDriver
	url   string
	armed bool
}

func (d *adopted) TabURL() (string, error) { return d.url, nil }
func (d *adopted) TabID() int              { return 42 }
func (d *adopted) ArmSubmitGuard(context.Context) (submitGuard, error) {
	d.armed = true
	return &fakeGuard{drv: d.fakeDriver, decisions: []string{"approved"}}, nil
}

// tabNode runs a node with config on the open tab drv, failing the test if it
// opens a new one.
func tabNode(t *testing.T, ctx context.Context, drv *adopted, config map[string]interface{}) (map[string]interface{}, error) {
	t.Helper()
	policyServer(t, nil)
	n := &Node{writer: zurich,
		open: func(context.Context, string) (driver, func(), error) {
			return nil, nil, errors.New("a new tab was opened")
		},
		openTab: func(_ context.Context, tab int) (driver, error) {
			if tab != 42 {
				t.Errorf("took tab %d", tab)
			}
			return drv, nil
		},
	}
	full := map[string]interface{}{"url": "https://example.test/start", "goal": "Search for zurich", "api_key": "k"}
	for k, v := range config {
		full[k] = v
	}
	out, err := n.Execute(ctx, workflow.NodeInput{}, full)
	if err != nil {
		return nil, err
	}
	return out[0].Items[0].JSON, nil
}

func TestARunOnAnOpenTabUsesItAndLeavesIt(t *testing.T) {
	for _, id := range []interface{}{float64(42), "42"} {
		drv := &adopted{fakeDriver: &fakeDriver{}, url: "https://example.test/step3"}
		res, err := tabNode(t, testCtx(), drv, map[string]interface{}{"tab_id": id})
		if err != nil || res["status"] != "done" || res["tab_id"] != 42 || len(drv.executed) != 2 || drv.armed {
			t.Fatalf("tab_id %v: %v %v, executed %v armed %v", id, res, err, drv.executed, drv.armed)
		}
	}
}

func TestARunOnAnOpenTabRefusesAnotherSite(t *testing.T) {
	drv := &adopted{fakeDriver: &fakeDriver{}, url: "https://bank.example/account"}
	_, err := tabNode(t, testCtx(), drv, map[string]interface{}{"tab_id": float64(42)})
	if err == nil || !strings.Contains(err.Error(), "bank.example") || len(drv.executed) != 0 {
		t.Fatalf("err %v, executed %v", err, drv.executed)
	}
	for _, bad := range []interface{}{"x", float64(-1), 1.5, true} {
		if _, err := tabNode(t, testCtx(), drv, map[string]interface{}{"tab_id": bad}); !errors.Is(err, workflow.ErrInvalidConfig) {
			t.Errorf("tab_id %v: %v", bad, err)
		}
	}
}

// An AI-started run is refused where it could not tell whether the tab holds a
// parked application, and on a site its kind may not drive, before anything
// reaches the tab.
func TestAnAIRunOnAnOpenTabIsHeldToTheAgentRules(t *testing.T) {
	t.Setenv(EnvAICaller, "chat")
	drv := &adopted{fakeDriver: &fakeDriver{}, url: "https://example.test/step3"}
	if _, err := tabNode(t, testCtx(), drv, map[string]interface{}{"tab_id": float64(42)}); err == nil || len(drv.executed) != 0 || drv.armed {
		t.Fatalf("without a database: %v, executed %v", err, drv.executed)
	}
	db := testdb.Open(t).DB
	ctx := vault.ContextWithDB(testCtx(), db)
	res, err := tabNode(t, ctx, drv, map[string]interface{}{"tab_id": float64(42)})
	if err != nil || res["status"] != "done" || !drv.armed {
		t.Fatalf("an allowed tab: %v %v armed %v", res, err, drv.armed)
	}
	app := &applications.Application{ProfileID: "default", Kind: applications.KindJob,
		Job: &applications.JobDetails{Title: "E", Company: "A", URL: "https://example.test/1"}}
	if err := applications.NewStore(db).Create(context.Background(), app); err != nil {
		t.Fatal(err)
	}
	st := applypark.Store{DB: db, Profile: "default"}
	if err := st.RecordOpen(context.Background(), "at-A", 42); err != nil {
		t.Fatal(err)
	}
	if err := st.Bind(context.Background(), applypark.BindRequest{ApplicationID: app.ID, TaskID: "at-A", TabID: 42, Origin: "https://example.test",
		Live: []applypark.LiveTab{{TabID: 42, GroupTitle: "Coder · Fill", URL: "https://example.test/apply"}}}); err != nil {
		t.Fatal(err)
	}
	drv = &adopted{fakeDriver: &fakeDriver{}, url: "https://example.test/step3"}
	if _, err := tabNode(t, ctx, drv, map[string]interface{}{"tab_id": float64(42)}); err == nil || !strings.Contains(err.Error(), "parked") && !strings.Contains(err.Error(), "waits for the person") || drv.armed {
		t.Fatalf("a parked tab: %v", err)
	}
}

func TestKeepTabLeavesANewTabOpen(t *testing.T) {
	for keep, wantClosed := range map[bool]int{false: 1, true: 0} {
		policyServer(t, nil)
		closed := 0
		drv := &adopted{fakeDriver: &fakeDriver{}, url: "https://example.test/"}
		n := &Node{writer: zurich, open: func(context.Context, string) (driver, func(), error) { return drv, func() { closed++ }, nil }}
		out, err := n.Execute(testCtx(), workflow.NodeInput{}, map[string]interface{}{
			"url": "https://example.test/", "goal": "Search for zurich", "api_key": "k", "keep_tab": keep,
		})
		if err != nil || closed != wantClosed {
			t.Fatalf("keep_tab %v: closed %d, %v", keep, closed, err)
		}
		if got := out[0].Items[0].JSON["tab_id"]; keep != (got == 42) {
			t.Fatalf("keep_tab %v: tab_id %v", keep, got)
		}
	}
}
