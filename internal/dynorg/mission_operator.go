package dynorg

import "github.com/monoes/mono-agent/internal/tasks"

// operatorActor is the operator's identity, which the store requires for the few writes
// only the operator may make: a session's spend, the branch and merge artifacts, and the
// close of a session. The mission's conductor makes those writes from the operator's own
// process, and only from the functions in operatorSites (mission_operator_test.go fails when
// another one appears). Use missionActor for everything else.
func operatorActor() tasks.Actor { return tasks.Actor{Kind: tasks.Human} }

// hostActor is operatorActor for a record the host made, not the person: a writer's branch and
// commits, and a merge. It has the operator's rights in the store, so a worker still cannot write
// those kinds, but the task history names the host ("host") instead of the person (#1862). The
// same allowlist (operatorSites) holds its call sites.
func hostActor() tasks.Actor { return tasks.Actor{Kind: tasks.Human, Host: true} }
