package desktopctl_test

import (
	"context"
	"os"
	"strings"
	"testing"

	. "github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/desktoptest"
)

type openRun struct{}

func (openRun) Access(Caller, App) string      { return AccessUse }
func (openRun) PreApproved(Caller, App) bool   { return true }
func (openRun) Opens(Caller, App, string) bool { return false }

type vault struct{}

func (vault) Secret(context.Context, Caller, App, string) (string, error) { return "hunter2", nil }

func TestASecretGoesOnlyIntoAPasswordFieldOfAGrantedRun(t *testing.T) {
	b, drv, user := desktoptest.Broker(t)
	drv.Tree.Children = append(drv.Tree.Children, &Node{Ref: "x", Role: "textfield", Name: "Password", States: []string{"secure"}})
	v := see(t, b)
	args := ActArgs{Action: ActSetValue, Observation: v.Observation, Element: element(t, v, "Password"), Secret: "mail"}
	b.Vault = vault{}
	if _, err := b.Act(context.Background(), agent, args); code(err) != CodeForbidden {
		t.Fatalf("without a grant: %v", err)
	}
	b.Authorities = []Authority{openRun{}}
	var seen []Performed
	b.OnAct = func(_ Caller, p Performed) { seen = append(seen, p) }
	res, err := b.Act(context.Background(), agent, args)
	if err != nil {
		t.Fatal(err)
	}
	if drv.Acted[0].Text != "hunter2" || len(user.Asked) != 0 || len(seen) != 1 || seen[0].Text != "" {
		t.Fatalf("%+v %+v", drv.Acted, seen)
	}
	record, _ := os.ReadFile(b.Paths.Record)
	if strings.Contains(string(record)+res.View.Elements, "hunter2") {
		t.Fatal("the secret leaked")
	}
	args.Element = element(t, res.View, "Body")
	args.Observation = res.View.Observation
	if _, err := b.Act(context.Background(), agent, args); code(err) != CodeForbidden {
		t.Fatalf("into a plain field: %v", err)
	}
}
