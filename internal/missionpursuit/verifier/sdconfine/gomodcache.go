package sdconfine

import (
	"os"
	"path/filepath"
	"strings"
)

// UserGoModCache is the module cache `go env GOMODCACHE` reports for this user, worked out without running go: GOMODCACHE from
// the environment, then from go's own settings file (GOENV, default <config folder>/go/env), else the first GOPATH entry (from
// the same places, default ~/go) with /pkg/mod. "" where none is an absolute path. getenv is the app's environment.
func UserGoModCache(getenv func(string) string, home string) string {
	file := goEnvFile(getenv, home)
	if v := goSetting(getenv, file, "GOMODCACHE"); v != "" {
		return v
	}
	gopath := goSetting(getenv, file, "GOPATH")
	if gopath == "" && home != "" {
		gopath = filepath.Join(home, "go")
	}
	if first, _, _ := strings.Cut(gopath, string(os.PathListSeparator)); filepath.IsAbs(first) {
		return filepath.Join(first, "pkg", "mod")
	}
	return ""
}

// PrivateModules says why the module cache may hold private modules, or "" where nothing says so: GOPRIVATE, GONOSUMDB or
// GONOPROXY set, or named in GOFLAGS, in the app's environment or in go's settings file. getenv is the app's environment.
func PrivateModules(getenv func(string) string, home string) string {
	file := goEnvFile(getenv, home)
	for _, src := range []struct {
		where string
		get   func(string) string
	}{{"the app's environment", getenv}, {"go's settings file", func(k string) string { return file[k] }}} {
		for _, k := range []string{"GOPRIVATE", "GONOSUMDB", "GONOPROXY"} {
			if strings.TrimSpace(src.get(k)) != "" {
				return k + " is set in " + src.where
			}
			if strings.Contains(strings.ToUpper(src.get("GOFLAGS")), k) {
				return "GOFLAGS names " + k + " in " + src.where
			}
		}
	}
	return ""
}

// goSetting is the absolute value of k from the environment, else from go's settings file ("" for neither).
func goSetting(getenv func(string) string, file map[string]string, k string) string {
	v := getenv(k)
	if v == "" {
		v = file[k]
	}
	if first, _, _ := strings.Cut(v, string(os.PathListSeparator)); !filepath.IsAbs(first) {
		return ""
	}
	return filepath.Clean(v)
}

func goEnvFile(getenv func(string) string, home string) map[string]string {
	p := getenv("GOENV")
	if p == "off" {
		return nil
	}
	if p == "" {
		cfg := getenv("XDG_CONFIG_HOME")
		if !filepath.IsAbs(cfg) {
			if home == "" {
				return nil
			}
			cfg = filepath.Join(home, ".config")
		}
		p = filepath.Join(cfg, "go", "env")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}
