// Package interp resolves the interpreter that runs a script by file
// extension. Profile tools and skill scripts share it so both pick the
// same program and fail with the same actionable error.
package interp

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// Resolver holds the host probes; tests replace them.
type Resolver struct {
	GOOS     string
	LookPath func(file string) (string, error)
	Stat     func(name string) (os.FileInfo, error)
}

// Default is the resolver used by Resolve: the real host.
var Default = Resolver{GOOS: runtime.GOOS, LookPath: exec.LookPath, Stat: os.Stat}

// Resolve returns the program and leading args that run scriptPath.
// ext is matched as given (callers lowercase when they want
// case-insensitive matching). An unknown ext runs scriptPath directly.
func Resolve(ext, scriptPath string) (string, []string, error) {
	return Default.Resolve(ext, scriptPath)
}

// Resolve is the method form of the package-level Resolve.
func (r Resolver) Resolve(ext, scriptPath string) (string, []string, error) {
	var (
		candidates []string
		lead       []string
	)
	switch ext {
	case ".sh":
		candidates = []string{"sh"}
	case ".bash":
		candidates = []string{"bash"}
	case ".py":
		candidates = []string{"python3", "python", "py"}
	case ".js", ".cjs", ".mjs":
		candidates = []string{"node"}
	default:
		return scriptPath, nil, nil
	}

	// /bin/sh is absolute, so a hostile PATH cannot redirect it.
	if ext == ".sh" && r.GOOS != "windows" && r.Stat != nil {
		if _, err := r.Stat("/bin/sh"); err == nil {
			return "/bin/sh", []string{scriptPath}, nil
		}
	}

	for _, name := range candidates {
		p, err := r.LookPath(name)
		if err != nil || p == "" {
			continue
		}
		if name == "py" {
			// Windows launcher: -3 picks Python 3.
			lead = []string{"-3"}
		}
		return p, append(lead, scriptPath), nil
	}

	return "", nil, r.missing(ext, candidates)
}

func (r Resolver) missing(ext string, candidates []string) error {
	looked := strings.Join(candidates, ", ")
	return fmt.Errorf(
		"cannot run %s script: no interpreter found on PATH (looked for %s); "+
			"install %s, or ship the tool as .py/.js or a compiled binary",
		ext, looked, hint(ext, candidates))
}

func hint(ext string, candidates []string) string {
	switch ext {
	case ".py":
		return "Python 3"
	case ".js", ".cjs", ".mjs":
		return "Node.js"
	default:
		return candidates[0]
	}
}
