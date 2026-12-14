//go:build windows

package tunhelper

import (
	"context"
	"errors"
	"syscall"
)

func SendFD(sockPath string, fd int, name string) error {
	return errors.New("SCM_RIGHTS is not supported on Windows")
}

func SendFDAndServe(sockPath string, fd int, name string) error {
	return errors.New("SCM_RIGHTS is not supported on Windows")
}

type fdListener struct{}

func openFDListener(sockPath string) (*fdListener, error) {
	return nil, errors.New("SCM_RIGHTS is not supported on Windows")
}

func (*fdListener) accept(ctx context.Context) (*ReceivedDevice, error) {
	return nil, errors.New("SCM_RIGHTS is not supported on Windows")
}

func ListenForFD(ctx context.Context, sockPath string) (*ReceivedDevice, error) {
	return nil, errors.New("SCM_RIGHTS is not supported on Windows")
}

func closeFD(fd int) error {
	return syscall.Close(syscall.Handle(fd))
}

// DupFD is a no-op on Windows, where TUN runs in-process.
func DupFD(fd int) (int, error) {
	return fd, nil
}
