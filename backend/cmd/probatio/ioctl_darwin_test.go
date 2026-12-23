package main

import (
	"syscall"
	"unsafe"
)

func ioctlPtr(fd int, req uint, buf []byte) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), uintptr(req), uintptr(unsafe.Pointer(&buf[0]))); e != 0 {
		return e
	}
	return nil
}
