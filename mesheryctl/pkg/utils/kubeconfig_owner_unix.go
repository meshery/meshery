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

	if err := os.Chown(tmpPath, int(stat.Uid), int(stat.Gid)); err != nil {
		return fmt.Errorf("failed to preserve kubeconfig ownership: %w", err)
	}

	return nil
}
