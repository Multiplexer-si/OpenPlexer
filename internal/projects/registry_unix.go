//go:build unix

package projects

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"syscall"
	"time"
)

func ownedWithMode(info fs.FileInfo, forbidden fs.FileMode) bool {
	return info.Mode().Perm()&forbidden == 0 && info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid())
}

func openRegistry(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

func lockRegistry(dir *os.File) error {
	return syscall.Flock(int(dir.Fd()), syscall.LOCK_EX)
}

func lockRegistryContext(ctx context.Context, dir *os.File) error {
	if ctx.Done() == nil {
		return lockRegistry(dir)
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			return err
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	return ctx.Err()
}
