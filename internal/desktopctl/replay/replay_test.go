package replay_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/desktoptest"
	"github.com/monoes/mono-agent/internal/desktopctl/replay"
)

var agent = desktopctl.Caller{Session: "a"}

// helper answers requests as the socket would.
type helper struct{ b *desktopctl.Broker }

func (h helper) Call(ctx context.Context, req desktopctl.Request) (desktopctl.Response, error) {
	req.Version = 1
	res := h.b.Handle(ctx, agent, req)
	if res.Error != nil {
		return res, res.Error
	}
	return res, nil
}

// preApproved is an open-ended grant.
type preApproved struct{}

func (preApproved) Access(desktopctl.Caller, desktopctl.App) string      { return desktopctl.AccessUse }
func (preApproved) PreApproved(desktopctl.Caller, desktopctl.App) bool   { return true }
func (preApproved) Opens(desktopctl.Caller, desktopctl.App, string) bool { return false }

func setup(t *testing.T) (helper, *desktoptest.Driver, *desktoptest.User) {
	t.Helper()
	b, drv, user := desktoptest.Broker(t)
	log := &desktopctl.RunLog{}
	b.OnAct, b.History = log.Add, log.Of
	return helper{b}, drv, user
}

// do performs one action on the element whose line contains name.
func do(t *testing.T, h helper, action, name, text string) {
	t.Helper()
	ctx := context.Background()
	v, err := h.b.See(ctx, agent, desktopctl.SeeArgs{App: "Notes"})
	if err != nil {
		t.Fatal(err)
	}
	id := ""
	for _, line := range strings.Split(v.Elements, "\n") {
		if strings.Contains(line, name) {
			id = strings.Fields(line)[0]
		}
	}
	if _, err := h.b.Act(ctx, agent, desktopctl.ActArgs{Action: action, Observation: v.Observation, Element: id, Text: text}); err != nil {
		t.Fatal(err)
	}
}

func record(t *testing.T, h helper, o replay.Options) *replay.Script {
	t.Helper()
	res, err := h.Call(context.Background(), desktopctl.Request{Op: desktopctl.OpHistory})
	if err != nil {
		t.Fatal(err)
	}
	s, err := replay.FromRun("test", res.History, o)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAReplayFindsTargetsByStructureNotPosition(t *testing.T) {
	h, drv, _ := setup(t)
	do(t, h, desktopctl.ActClick, "New Note", "")
	s := record(t, h, replay.Options{})
	drv.Tree.Children = append([]*desktopctl.Node{desktoptest.Ref("button", "Other")}, drv.Tree.Children...)
	drv.Acted = nil
	rep := replay.Run(context.Background(), h, s, nil)
	if !rep.Done || len(drv.Acted) != 1 {
		t.Fatalf("%+v %+v", rep, drv.Acted)
	}
}

func TestAReplayStopsOnAmbiguityAndOnAMissingTarget(t *testing.T) {
	for name, change := range map[string]func(*desktoptest.Driver){
		"ambiguous": func(d *desktoptest.Driver) {
			d.Tree.Children = append(d.Tree.Children, desktoptest.Ref("button", "New Note"))
		},
		"gone": func(d *desktoptest.Driver) { d.Tree.Children = d.Tree.Children[1:] },
	} {
		h, drv, _ := setup(t)
		do(t, h, desktopctl.ActClick, "New Note", "")
		do(t, h, desktopctl.ActClick, "New Note", "")
		s := record(t, h, replay.Options{})
		change(drv)
		drv.Acted = nil
		rep := replay.Run(context.Background(), h, s, nil)
		if rep.Done || len(drv.Acted) != 0 || len(rep.Steps) != 1 || rep.Stopped == "" {
			t.Fatalf("%s: %+v %+v", name, rep, drv.Acted)
		}
	}
}

func TestAnElementThatWasNotUniqueCannotBeSaved(t *testing.T) {
	h, drv, _ := setup(t)
	drv.Tree.Children = append(drv.Tree.Children, desktoptest.Ref("button", "New Note"))
	do(t, h, desktopctl.ActClick, "New Note", "")
	res, _ := h.Call(context.Background(), desktopctl.Request{Op: desktopctl.OpHistory})
	if _, err := replay.FromRun("x", res.History, replay.Options{}); err == nil {
		t.Fatal("saved a step that only its position identifies")
	}
}

func TestASendIsAskedAgainEvenUnderAGrant(t *testing.T) {
	h, drv, user := setup(t)
	h.b.Authorities = []desktopctl.Authority{preApproved{}}
	do(t, h, desktopctl.ActClick, "Send", "")
	s := record(t, h, replay.Options{})
	if len(user.Asked) != 0 || s.Steps[0].Level != desktopctl.LevelConseq {
		t.Fatalf("%+v", s.Steps)
	}
	drv.Acted = nil
	user.Yes = false
	if rep := replay.Run(context.Background(), h, s, nil); rep.Done || len(drv.Acted) != 0 || len(user.Asked) != 1 {
		t.Fatalf("%+v %+v", rep, drv.Acted)
	}
}

func TestARecordedSendIsAskedEvenIfItNoLongerLooksLikeOne(t *testing.T) {
	h, _, user := setup(t)
	do(t, h, desktopctl.ActClick, "New Note", "")
	s := record(t, h, replay.Options{})
	s.Steps[0].Level = desktopctl.LevelConseq
	if rep := replay.Run(context.Background(), h, s, nil); !rep.Done || len(user.Asked) != 1 {
		t.Fatalf("%+v asked %d", rep, len(user.Asked))
	}
}

func TestTypedTextIsAnInputUnlessKeptAndSecretsAreNeverKept(t *testing.T) {
	h, drv, _ := setup(t)
	do(t, h, desktopctl.ActSetValue, "Body", "hello world")
	s := record(t, h, replay.Options{})
	path := filepath.Join(t.TempDir(), "test.json")
	if err := replay.Save(path, s); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "hello") || len(s.Inputs) != 1 {
		t.Fatalf("%s", raw)
	}
	if rep := replay.Run(context.Background(), h, s, nil); rep.Done {
		t.Fatal("ran without its input")
	}
	drv.Acted = nil
	if rep := replay.Run(context.Background(), h, s, map[string]string{s.Inputs[0]: "bye"}); !rep.Done || drv.Acted[0].Text != "bye" {
		t.Fatalf("%+v %+v", rep, drv.Acted)
	}
	if kept := record(t, h, replay.Options{KeepText: true, Last: 1}); kept.Steps[0].Text != "bye" {
		t.Fatalf("%+v", kept.Steps[0])
	}
	// Made-up values that only have the shape of secrets.
	fakes := []string{"sk-" + "proj-" + strings.Repeat("Ab3d", 4), "4111 1111 1111 1111", "my pass" + "word is x", "Tr0ub4dor&3xyz"}
	for _, fake := range fakes {
		do(t, h, desktopctl.ActSetValue, "Body", fake)
		kept := record(t, h, replay.Options{KeepText: true, Last: 1})
		if kept.Steps[0].Text != "" || kept.Steps[0].Input == "" {
			t.Fatalf("%q was stored", fake)
		}
	}
}

func TestAnUnverifiedRunIsNotSavedAndAnUncertainStepStopsAReplay(t *testing.T) {
	h, drv, _ := setup(t)
	do(t, h, desktopctl.ActClick, "New Note", "")
	do(t, h, desktopctl.ActClick, "New Note", "")
	s := record(t, h, replay.Options{})
	drv.OnAct = func(*desktoptest.Driver, desktopctl.Action) (desktopctl.Delivery, error) {
		return desktopctl.Delivery{State: "delivery_uncertain", Retry: "unsafe"}, nil
	}
	drv.Acted = nil
	rep := replay.Run(context.Background(), h, s, nil)
	if rep.Done || len(drv.Acted) != 1 {
		t.Fatalf("%+v %d", rep, len(drv.Acted))
	}
	res, _ := h.Call(context.Background(), desktopctl.Request{Op: desktopctl.OpHistory})
	if _, err := replay.FromRun("x", res.History, replay.Options{}); err == nil {
		t.Fatal("saved a run with an uncertain delivery")
	}
}

func TestHistoryIsTheCallersOwn(t *testing.T) {
	h, _, _ := setup(t)
	do(t, h, desktopctl.ActClick, "New Note", "")
	res := h.b.Handle(context.Background(), desktopctl.Caller{Session: "other"}, desktopctl.Request{Version: 1, Op: desktopctl.OpHistory})
	if len(res.History) != 0 {
		t.Fatalf("%+v", res.History)
	}
}

func TestNamesThatLeaveTheDirectoryAreRefused(t *testing.T) {
	for _, n := range []string{"", "../x", "a/b", ".hidden", `a\b`} {
		if _, err := replay.Path(t.TempDir(), n); err == nil {
			t.Errorf("%q accepted", n)
		}
	}
}
