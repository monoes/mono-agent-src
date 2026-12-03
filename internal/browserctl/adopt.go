package browserctl

import (
	"database/sql"
	"errors"
	"time"

	"github.com/monoes/mono-agent/internal/extension"
)

// For a driver that takes over an open tab and follows it from page to page
// (the browser.jev node with a tab_id).

// CheckParked refuses a tab an application holds (parked for the person, or
// another task's), as every agent command is refused it; it fails closed
// without a database.
func CheckParked(db *sql.DB, tab int) error {
	if db == nil {
		return errors.New("there is no database to check whether the tab holds a parked application")
	}
	return (&Session{policy: Policy{Agent: true}, db: db}).parkGuard(tab)
}

// FollowingPage is the session's tab as a page whose commands are not bound to
// the origin the tab was on when it was chosen. Its user must check every page
// it reads or acts on against the policy itself.
func (s *Session) FollowingPage() *extension.ExtensionPage {
	return extension.NewExtensionPage(unpinned{s}, s.tabID)
}

type unpinned struct{ s *Session }

func (u unpinned) SendCommand(cmd *extension.Command, timeout time.Duration) (*extension.Response, error) {
	return u.s.sender.SendCommandTo(u.s.target, cmd, timeout)
}
