// wails-app/app_summary.go
//
// Dashboard data. Everything here shells out to `monoagentcli … --json`:
// the CLI owns the facts (see app_orgs.go's header); this file only
// forwards them. No SQL.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

const (
	summaryCLITimeout    = 20 * time.Second
	orgSummaryCLITimeout = 60 * time.Second
)

// rawCLI runs `monoagentcli --profile <active> --json <args…>` and returns
// stdout verbatim, or {"error": …}.
func (a *App) rawCLI(timeout time.Duration, args ...string) string {
	full, err := a.scopedArgs(args...)
	if err != nil {
		return aiError(err)
	}
	return a.runRawCLI(timeout, full)
}

// runRawCLI runs the finished argv full and returns stdout verbatim, or
// {"error": …}.
func (a *App) runRawCLI(timeout time.Duration, full []string) string {
	cliBin, err := findMonoAgentCLI()
	if err != nil {
		return aiError(err)
	}
	ctx, cancel := context.WithTimeout(a.parentCtx(), timeout)
	defer cancel()
	cmd := cliCommandContext(ctx, cliBin, full...)
	out, err := cmd.Output()
	return cliResultJSON(cliBin, out, err)
}

// cliJSON runs rawCLI and decodes its stdout into result, turning the
// {"error": …} shape into an error. Bounded by timeout, unlike runMonoCLI:
// these bindings are polled, and a stalled CLI must not pile up processes.
func (a *App) cliJSON(timeout time.Duration, result interface{}, args ...string) error {
	return decodeCLIJSON(a.rawCLI(timeout, args...), result)
}

// globalJSON is cliJSON for a machine-wide command, which names no profile.
func (a *App) globalJSON(timeout time.Duration, result interface{}, args ...string) error {
	return decodeCLIJSON(a.runRawCLI(timeout, unscopedCLIArgs(args...)), result)
}

func decodeCLIJSON(out string, result interface{}) error {
	var e struct {
		Error *string `json:"error"`
	}
	if json.Unmarshal([]byte(out), &e) == nil && e.Error != nil {
		return errors.New(*e.Error)
	}
	return decodeCLIOutput("monoagentcli", []byte(out), result)
}

// GetSummary returns `monoagentcli summary --json` verbatim.
func (a *App) GetSummary() string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	return a.rawCLI(summaryCLITimeout, "summary")
}

// GetSummarySections returns `summary --section <csv>` verbatim — the
// cheap, Jev-free counts other surfaces poll (e.g. the HIL badge).
func (a *App) GetSummarySections(sections string) string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	return a.rawCLI(summaryCLITimeout, "summary", "--section", sections)
}

// GetOrgSummary returns `monoagentcli org summary [--fast]` verbatim.
func (a *App) GetOrgSummary(fast bool) string {
	if err := a.signedOut(); err != nil {
		return loginRequiredJSON(err)
	}
	args := []string{"org", "summary"}
	if fast {
		args = append(args, "--fast")
	}
	return a.rawCLI(orgSummaryCLITimeout, args...)
}

// DashboardStats feeds the Sidebar and StatusBar (same JSON keys as before
// the dashboard moved to `summary`), now filled from `summary`.
type DashboardStats struct {
	ActiveSessions     int              `json:"active_sessions"`
	TotalWorkflows     int              `json:"total_workflows"`
	ExecutionsByStatus map[string]int   `json:"executions_by_status"`
	TotalPeople        int              `json:"total_people"`
	TotalLists         int              `json:"total_lists"`
	Sessions           []SessionSummary `json:"sessions"`
	DBPath             string           `json:"db_path"`
}

type SessionSummary struct {
	Platform string `json:"platform"`
	Username string `json:"username"`
	Expiry   string `json:"expiry"`
	Active   bool   `json:"active"`
}

// statsSummary is the slice of `summary --json` DashboardStats is built from.
type statsSummary struct {
	Workflows struct {
		Total int `json:"total"`
	} `json:"workflows"`
	Executions struct {
		Running int `json:"running"`
		Queued  int `json:"queued"`
	} `json:"executions"`
	People struct {
		Total int `json:"total"`
		Lists int `json:"lists"`
	} `json:"people"`
	Accounts struct {
		Active   int `json:"active"`
		Sessions []struct {
			Platform string `json:"platform"`
			Username string `json:"username"`
			Expiry   string `json:"expiry"`
			Status   string `json:"status"`
		} `json:"sessions"`
	} `json:"accounts"`
}

func (a *App) GetDashboardStats() DashboardStats {
	if a.signedOut() != nil {
		return DashboardStats{}
	}
	stats := DashboardStats{ExecutionsByStatus: map[string]int{}, DBPath: a.dbPath}
	var s statsSummary
	// On failure the Sidebar/StatusBar show zeros; the dashboard itself
	// reads GetSummary and surfaces the CLI's error there.
	if err := a.cliJSON(summaryCLITimeout, &s, "summary", "--section", "workflows,executions,people,accounts"); err != nil {
		return stats
	}
	stats.TotalWorkflows = s.Workflows.Total
	stats.TotalPeople = s.People.Total
	stats.TotalLists = s.People.Lists
	stats.ActiveSessions = s.Accounts.Active
	stats.ExecutionsByStatus["RUNNING"] = s.Executions.Running
	stats.ExecutionsByStatus["QUEUED"] = s.Executions.Queued
	for _, r := range s.Accounts.Sessions {
		stats.Sessions = append(stats.Sessions, SessionSummary{Platform: r.Platform, Username: r.Username,
			Expiry: r.Expiry, Active: r.Status != "expired"})
	}
	return stats
}

// GetRecentExecutions lists recent runs across the profile, newest first
// (`workflow executions --all`).
func (a *App) GetRecentExecutions(limit int) ([]WorkflowExecutionSummary, error) {
	if err := a.signedOut(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}
	rows := []WorkflowExecutionSummary{}
	if err := a.cliJSON(summaryCLITimeout, &rows, "workflow", "executions", "--all", "--limit", strconv.Itoa(limit)); err != nil {
		return nil, err
	}
	return rows, nil
}
