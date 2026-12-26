//go:build unix

package utils

import (
	"fmt"
	"os"
	"syscall"
)

func preserveKubeconfigGroup(originalInfo os.FileInfo, tmpPath string) error {
	stat, ok := originalInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("unable to read original kubeconfig group ownership")
	}

	// Non-root callers cannot assign a foreign UID to the replacement.
	uid := -1
	if os.Geteuid() == 0 {
		uid = int(stat.Uid)
	}

	if err := os.Chown(tmpPath, uid, int(stat.Gid)); err != nil {
		return fmt.Errorf("failed to preserve kubeconfig ownership: %w", err)
	}

	return nil
}
