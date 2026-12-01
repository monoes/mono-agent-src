package orgenv

import (
	"context"

	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/orgdesign"
)

// ChatOrgWriteRefusal says why a chat without run execution may not write the
// document of org name in root, or "" when it may. Where monomind runs unsigned
// orgs, a live daemon takes a written document's schedule, prechecks and roles
// up by itself; a running org may take the change up live, signed or not for
// the parts a signature leaves out. name is empty for an org not named yet.
func ChatOrgWriteRefusal(ctx context.Context, root, name string) string {
	if !SigningOn(ctx, root) {
		return "this monomind (older than 2.21) would run the changed org without the user's signature"
	}
	if name == "" || !orgdesign.ValidOrgName(name) {
		return ""
	}
	running := monomind.OrgRunLive(root, name)
	if doc, err := orgdesign.Load(root, name); err == nil && doc.Status == "running" {
		running = true
	}
	if running {
		return "org " + name + " is running, and the change could reach it live"
	}
	return ""
}
