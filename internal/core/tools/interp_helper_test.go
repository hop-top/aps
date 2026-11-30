package tools

import "os/exec"

func execLookSh() (string, error) { return exec.LookPath("sh") }
