//go:build !darwin

package desktopctl

type noProcs struct{}

// NewProcs has no implementation here yet: nobody can ask for a run grant.
func NewProcs() Procs { return noProcs{} }

func (noProcs) Chain(int) []Proc                    { return nil }
func (noProcs) Args(int) ([]string, []string, bool) { return nil, nil, false }

// KeepAwake does nothing here.
func KeepAwake() (release func()) { return func() {} }
