//go:build unix

package nodeshim

import "syscall"

func execve(path string, args, env []string) error { return syscall.Exec(path, args, env) }
