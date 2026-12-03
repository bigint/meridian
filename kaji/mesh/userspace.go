//go:build linux

package mesh

import (
	"fmt"
	"sync"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/ipc"
	"golang.zx2c4.com/wireguard/tun"
)

var (
	userspaceMu sync.Mutex
	userspace   *device.Device
)

// startUserspace runs wireguard-go on /dev/net/tun for wg0, for a kernel
// without the WireGuard module, such as an unprivileged LXC container's
// host. It lives as long as this process, and answers wgctrl on its UAPI
// socket like the kernel would.
func startUserspace() error {
	userspaceMu.Lock()
	defer userspaceMu.Unlock()
	if userspace != nil {
		return nil
	}
	t, err := tun.CreateTUN(Interface, MTU)
	if err != nil {
		return fmt.Errorf("tun: %w", err)
	}
	logger := device.NewLogger(device.LogLevelError, "kaji mesh: ")
	dev := device.NewDevice(t, conn.NewDefaultBind(), logger)
	file, err := ipc.UAPIOpen(Interface)
	if err != nil {
		dev.Close()
		return fmt.Errorf("uapi: %w", err)
	}
	ln, err := ipc.UAPIListen(Interface, file)
	if err != nil {
		dev.Close()
		return fmt.Errorf("uapi: %w", err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go dev.IpcHandle(c)
		}
	}()
	if err := dev.Up(); err != nil {
		ln.Close()
		dev.Close()
		return err
	}
	userspace = dev
	return nil
}
