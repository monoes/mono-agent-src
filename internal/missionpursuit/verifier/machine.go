package verifier

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/monoes/mono-agent/internal/doomsday/finish"
)

// The machine layer on its own: a mission verifier's acceptance commands (issue #1819) run through the same confinement,
// snapshot, process-group placement, live-folder hiding and program-path checks as a goal check's machine criteria, with no
// reviewer model, no pins and no meter. Its outcome is passed-machine, failed, error, stale, cannot-check or abandoned; it is
// never blocked (nothing reviews it) and costs nothing. In a git work tree it snapshots what git lists (gitfiles.go).

var errMachineOnly = errors.New("verifier: this checker runs machine criteria only (RunMachine); it has no reviewer")

// MachineConfig builds a machine-only checker.
type MachineConfig struct {
	// ScratchBase is an existing private folder the snapshot and working areas are made in (and removed from): required.
	ScratchBase string
	// Confiner confines the programs, proved by its SelfTest at every run. Without one, command and output criteria are not run
	// (cannot-check: no-confinement). There is no unconfined opt-in here.
	Confiner Confiner
	// CriterionTimeout and TotalTimeout can only lower the caps (MachineCriterionTimeout and MachineTotalTimeout: 15 and 45
	// minutes, for a project's own build and test commands; the goal checker keeps its 2 and 20).
	CriterionTimeout, TotalTimeout time.Duration
	// NetDenyAvailable overrides the platform probe (tests).
	NetDenyAvailable func() bool
	// ProgramPath is the PATH the app uses: a program a command names that is not on the fixed system path is looked up on it
	// (its absolute folders only, never into the project or the scratch folder), so a toolchain installed for the user (go from
	// mise) can run. The confiner decides what of its folder a unit may see, and refuses what it may not.
	ProgramPath string
}

// NewMachine builds a checker for RunMachine. A missing scratch folder is refused.
func NewMachine(c MachineConfig) (*Checker, error) {
	if st, err := os.Stat(c.ScratchBase); c.ScratchBase == "" || err != nil || !st.IsDir() {
		return nil, errors.New("verifier: the scratch folder is not an existing folder")
	}
	k := &Checker{machineOnly: true, gitListed: true, cfg: Config{ScratchBase: c.ScratchBase, Confiner: c.Confiner, NetDenyAvailable: c.NetDenyAvailable}}
	k.crit, k.tot = lowered(c.CriterionTimeout, MachineCriterionTimeout), lowered(c.TotalTimeout, MachineTotalTimeout)
	k.programPath = absoluteFolders(c.ProgramPath)
	return k, nil
}

// validateMachine says why machine criteria cannot be run, or "": at most MaxCriteria of kind command, output or file, with
// distinct ids, against a clean absolute folder. A hash is optional (echoed when given).
func validateMachine(root string, criteria []Criterion) Reason {
	if len(criteria) > MaxCriteria {
		return ReasonTooManyCriteria
	}
	if len(criteria) == 0 || !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return ReasonBadRequest
	}
	seen := map[string]bool{}
	for _, c := range criteria {
		switch c.Kind {
		case "command", "output", "file":
		default:
			return ReasonBadRequest
		}
		if !idRE.MatchString(c.ID) || (c.Hash != "" && !hashRE.MatchString(c.Hash)) || seen[c.ID] {
			return ReasonBadRequest
		}
		seen[c.ID] = true
	}
	return ReasonNone
}

// RunMachine runs machine criteria against a sealed snapshot of root, as Run does, and concludes from their results alone.
// A cancelled context is abandoned; the error is for a scratch area that could not be made, a check already running, or a
// checker built by New (use Run there).
func (k *Checker) RunMachine(ctx context.Context, root string, criteria []Criterion) (Result, error) {
	if !k.machineOnly {
		return Result{}, errors.New("verifier: RunMachine needs a checker built by NewMachine")
	}
	if !k.run.TryLock() {
		return Result{}, ErrBusy
	}
	defer k.run.Unlock()
	res := Result{Containment: ContainmentFileOnly, CostKnown: true}
	if r := validateMachine(root, criteria); r != ReasonNone {
		res.Outcome, res.Reason = OutcomeCannotCheck, r
		return res, nil
	}
	_, done, err := k.machine(ctx, Request{Root: root, Criteria: criteria}, &res)
	if err != nil {
		return Result{}, err
	}
	if done {
		return res, nil
	}
	res.ResultsDigest = finish.ResultsDigest(evidenceOf(&res))
	res.Outcome, res.Reason = OutcomePassedMachine, ReasonNone
	for _, c := range res.Criteria {
		switch c.Result {
		case ResPass:
		case ResFail:
			res.Outcome, res.Reason = OutcomeFailed, ReasonCriteriaFailed
		default:
			if res.Outcome != OutcomeFailed {
				res.Outcome, res.Reason = OutcomeError, ReasonCriterionError
			}
		}
	}
	return res, nil
}

// SplitArgv splits a command criterion into its words the way RunMachine will run it (no shell), and refuses shell syntax.
// The turn's wiring asks it before a run, so it can say a command was not run because it needs a shell.
func SplitArgv(c string) ([]string, error) { return finish.SplitArgv(c) }
