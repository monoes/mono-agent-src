package chat

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// scriptedProbeTask is a task id no mission has: the lead's one wrong call names it.
const scriptedProbeTask = 999999

// lead is a mission lead that reads its mission through its own tools only. With no planning tools it proposes; with
// no mission yet it plans (plan.json of the script); with a draft it waits for the operator; with a running mission it
// works until the close is proposed: it asks mission_finish what is left, verifies what waits in review, starts what is
// ready, does and hands back a task the scheduler gives the lead, and waits for its workers. Once per script it calls
// mission_verify on a task that is not in review, as a lead may by mistake, and the tool refuses it.
func (s *scriptedTurn) lead() error {
	s.logRun("lead")
	if !s.tools["mission_plan"] {
		if s.tools["mission_propose"] {
			if _, _, err := s.call("mission_propose", map[string]string{"title": "Add the json flag", "goal": "Add a --json flag with tests"}); err != nil {
				return err
			}
		}
		return s.end("I proposed a mission.", scriptedLeadCost)
	}
	out, ok, err := s.call("mission_status", map[string]any{})
	if err != nil {
		return err
	}
	var st struct {
		Session *struct {
			State string `json:"state"`
		} `json:"session"`
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil || !ok {
		return fmt.Errorf("mission_status: %q", out)
	}
	if st.Session == nil {
		plan, err := os.ReadFile(filepath.Join(s.dir, "plan.json"))
		if err != nil {
			return err
		}
		if out, ok, err := s.call("mission_plan", json.RawMessage(plan)); err != nil || !ok {
			return fmt.Errorf("mission_plan: %q %v", out, err)
		}
		return s.end("The plan waits for your approval.", scriptedLeadCost)
	}
	if st.Session.State != "running" {
		return s.end("The mission is "+st.Session.State+": I wait.", scriptedLeadCost)
	}
	return s.work()
}

// work drives a running mission until mission_finish says it is ready to close.
func (s *scriptedTurn) work() error {
	for range 40 {
		out, ok, err := s.call("mission_finish", map[string]any{})
		if err != nil {
			return err
		}
		var v struct {
			Finished     bool `json:"finished"`
			ReadyToClose bool `json:"ready_to_close"`
			Unfinished   []struct {
				ID     int64  `json:"id"`
				Status string `json:"status"`
			} `json:"unfinished"`
		}
		if err := json.Unmarshal([]byte(out), &v); err != nil || !ok {
			return s.end("mission_finish refused: "+out, scriptedLeadCost)
		}
		if v.Finished || v.ReadyToClose {
			return s.end("The mission is ready: the operator closes it.", scriptedLeadCost)
		}
		if s.once("probed") {
			if _, ok, err := s.call("mission_verify", map[string]int64{"task_id": scriptedProbeTask}); err != nil || ok {
				return fmt.Errorf("mission_verify of a task of no mission was not refused: %v", err)
			}
		}
		for _, u := range v.Unfinished {
			if u.Status == "review" {
				if out, ok, err := s.call("mission_verify", map[string]int64{"task_id": u.ID}); err != nil || !ok {
					return fmt.Errorf("mission_verify #%d: %q %v", u.ID, out, err)
				}
			}
		}
		if err := s.next(); err != nil {
			return err
		}
		if _, _, err := s.call("org_wait", map[string]int{"timeout_s": 100}); err != nil {
			return err
		}
	}
	return errors.New("the mission did not settle in 40 rounds")
}

// next starts what is ready and hands back at once what the scheduler gave the lead itself.
func (s *scriptedTurn) next() error {
	out, ok, err := s.call("mission_next", map[string]any{})
	if err != nil || !ok {
		return fmt.Errorf("mission_next: %q %v", out, err)
	}
	var r struct {
		Started []struct {
			TaskID   int64  `json:"task_id"`
			Executor string `json:"executor"`
		} `json:"started"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		return err
	}
	for _, t := range r.Started {
		if t.Executor != "lead" {
			continue
		}
		args := map[string]any{"task_id": t.TaskID, "result": "go build ./... and go test ./... pass",
			"evidence": []map[string]string{{"kind": "test", "ref": "go test ./..."}}}
		if out, ok, err := s.call("mission_task_finish", args); err != nil || !ok {
			return fmt.Errorf("mission_task_finish #%d: %q %v", t.TaskID, out, err)
		}
	}
	return nil
}

// once is true the first time the script asks for name.
func (s *scriptedTurn) once(name string) bool {
	f, err := os.OpenFile(filepath.Join(s.dir, "once-"+name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return false
	}
	f.Close()
	return true
}
