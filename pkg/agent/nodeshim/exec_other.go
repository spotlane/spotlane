//go:build !unix

package nodeshim

func execve(string, []string, []string) error { return ErrUnsupported }
