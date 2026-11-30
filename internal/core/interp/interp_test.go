package interp

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func fake(goos string, onPath map[string]string, binSh bool) Resolver {
	return Resolver{
		GOOS: goos,
		LookPath: func(f string) (string, error) {
			if p, ok := onPath[f]; ok {
				return p, nil
			}
			return "", errors.New("not found")
		},
		Stat: func(n string) (os.FileInfo, error) {
			if binSh && n == "/bin/sh" {
				return nil, nil
			}
			return nil, os.ErrNotExist
		},
	}
}

func TestResolve(t *testing.T) {
	const s = "/t/x"
	tests := []struct {
		name     string
		goos     string
		path     map[string]string
		binSh    bool
		ext      string
		wantProg string
		wantArgs []string
		wantErr  bool
	}{
		{"py python3", "linux", map[string]string{"python3": "/u/python3", "python": "/u/python"}, false, ".py", "/u/python3", []string{s}, false},
		{"py falls to python", "windows", map[string]string{"python": `C:\py\python.exe`}, false, ".py", `C:\py\python.exe`, []string{s}, false},
		{"py falls to launcher", "windows", map[string]string{"py": `C:\Win\py.exe`}, false, ".py", `C:\Win\py.exe`, []string{"-3", s}, false},
		{"py none", "windows", nil, false, ".py", "", nil, true},
		{"sh: /bin/sh wins over PATH sh on linux", "linux", map[string]string{"sh": "/evil/sh"}, true, ".sh", "/bin/sh", []string{s}, false},
		{"sh: /bin/sh wins over PATH sh on darwin", "darwin", map[string]string{"sh": "/evil/sh"}, true, ".sh", "/bin/sh", []string{s}, false},
		{"sh: PATH sh when /bin/sh missing", "linux", map[string]string{"sh": "/x/sh"}, false, ".sh", "/x/sh", []string{s}, false},
		{"sh: /bin/sh, PATH lacks sh", "linux", nil, true, ".sh", "/bin/sh", []string{s}, false},
		{"sh missing unix", "linux", nil, false, ".sh", "", nil, true},
		{"sh missing windows ignores /bin/sh", "windows", nil, true, ".sh", "", nil, true},
		{"sh windows ignores /bin/sh, uses PATH", "windows", map[string]string{"sh": `C:\Git\sh.exe`}, true, ".sh", `C:\Git\sh.exe`, []string{s}, false},
		{"sh git-bash windows", "windows", map[string]string{"sh": `C:\Git\sh.exe`}, false, ".sh", `C:\Git\sh.exe`, []string{s}, false},
		{"bash", "linux", map[string]string{"bash": "/b/bash"}, false, ".bash", "/b/bash", []string{s}, false},
		{"bash missing", "linux", nil, false, ".bash", "", nil, true},
		{"js", "linux", map[string]string{"node": "/n/node"}, false, ".js", "/n/node", []string{s}, false},
		{"cjs", "linux", map[string]string{"node": "/n/node"}, false, ".cjs", "/n/node", []string{s}, false},
		{"mjs", "linux", map[string]string{"node": "/n/node"}, false, ".mjs", "/n/node", []string{s}, false},
		{"js missing", "linux", nil, false, ".js", "", nil, true},
		{"unknown direct", "linux", nil, false, ".rb", s, nil, false},
		{"no ext direct", "linux", nil, false, "", s, nil, false},
		{"upper ext direct", "linux", map[string]string{"python3": "/u/python3"}, false, ".PY", s, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prog, args, err := fake(tt.goos, tt.path, tt.binSh).Resolve(tt.ext, s)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if prog != tt.wantProg || !reflect.DeepEqual(args, tt.wantArgs) {
				t.Fatalf("got %q %v, want %q %v", prog, args, tt.wantProg, tt.wantArgs)
			}
		})
	}
}

func TestMissingErrorText(t *testing.T) {
	cases := []struct {
		ext   string
		wants []string
	}{
		{".py", []string{".py", "python3, python, py", "install Python 3", ".py/.js", "compiled binary"}},
		{".sh", []string{".sh", "looked for sh", "install sh", "compiled binary"}},
		{".bash", []string{".bash", "looked for bash", "install bash"}},
		{".js", []string{".js", "looked for node", "install Node.js"}},
		{".mjs", []string{".mjs", "looked for node", "install Node.js"}},
	}
	for _, c := range cases {
		_, _, err := fake("linux", nil, false).Resolve(c.ext, "/t/x")
		if err == nil {
			t.Fatalf("%s: want error", c.ext)
		}
		for _, w := range c.wants {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: %q missing %q", c.ext, err, w)
			}
		}
	}
}
