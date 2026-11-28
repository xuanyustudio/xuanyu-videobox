//go:build !windows

package drama

import "os/exec"

func hideWindow(cmd *exec.Cmd) {}
