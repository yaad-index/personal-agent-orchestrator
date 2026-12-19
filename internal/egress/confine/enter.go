//go:build linux

package confine

import (
	"bytes"
	"fmt"
	"os/exec"
	"strconv"
)

// Unmount takes the mount at path away inside the namespaces whose first
// process is pid, as their root: what was under it shows again, a mask's
// empty view for a folder a confined command no longer holds (ADR-0112 point
// 6). It leaves it lazily, so a file the command has open does not hold it.
func Unmount(pid int, path string) error { return enter(pid, "umount", "-l", path) }

// RemountReadOnly makes the mount at path read-only inside the namespaces
// whose first process is pid: a folder the command now holds only read-only.
func RemountReadOnly(pid int, path string) error {
	return enter(pid, "mount", "-o", "remount,bind,ro", path)
}

// enter runs a command in the user, mount and pid namespaces of pid (its
// /proc is that pid namespace's, which mount reads). The node
// user owns that user namespace, so it is root there with no privilege on
// the host.
func enter(pid int, args ...string) error {
	if pid <= 1 {
		return fmt.Errorf("no namespace to enter (pid %d)", pid)
	}
	cmd := exec.Command("nsenter", append([]string{"--target", strconv.Itoa(pid), "--user", "--mount", "--pid", "--preserve-credentials", "--"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s in the namespace of %d: %w: %s", args[0], pid, err, bytes.TrimSpace(out))
	}
	return nil
}
