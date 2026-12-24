package main

import "syscall"

// hiddenWindow keeps Windows from opening a console for the server.
func hiddenWindow() *syscall.SysProcAttr {
	const createNoWindow = 0x08000000
	return &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}
