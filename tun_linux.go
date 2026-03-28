package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/unix"
	"golang.zx2c4.com/wireguard/tun"
)

const (
	tunHeaderSize = 0
	tunDeviceName = "tun0"
)

// simpleTUN wraps a raw /dev/net/tun file descriptor without vnet_hdr,
// avoiding the complexity of virtio headers.
type simpleTUN struct {
	file *os.File
	name string
	mtu  int
}

func createTUN(mtu int) (tun.Device, string, error) {
	dev, err := newSimpleTUN("tun0", mtu)
	if err != nil {
		return nil, "", err
	}
	return dev, dev.name, nil
}

func newSimpleTUN(name string, mtu int) (*simpleTUN, error) {
	// Open /dev/net/tun
	fd, err := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/net/tun: %w", err)
	}

	// Set up TUN interface (IFF_TUN | IFF_NO_PI = raw IP packets, no extra header)
	var ifr [unix.IFNAMSIZ + 64]byte
	copy(ifr[:unix.IFNAMSIZ], name)
	flags := uint16(unix.IFF_TUN | unix.IFF_NO_PI)
	*(*uint16)(unsafe.Pointer(&ifr[unix.IFNAMSIZ])) = flags

	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), unix.TUNSETIFF, uintptr(unsafe.Pointer(&ifr[0])))
	if errno != 0 {
		unix.Close(fd)
		return nil, fmt.Errorf("TUNSETIFF: %v", errno)
	}

	// Read back the actual device name
	actualName := string(ifr[:unix.IFNAMSIZ])
	for i, b := range actualName {
		if b == 0 {
			actualName = actualName[:i]
			break
		}
	}

	file := os.NewFile(uintptr(fd), "/dev/net/tun")

	return &simpleTUN{file: file, name: actualName, mtu: mtu}, nil
}

func (t *simpleTUN) File() *os.File                 { return t.file }
func (t *simpleTUN) Name() (string, error)           { return t.name, nil }
func (t *simpleTUN) MTU() (int, error)               { return t.mtu, nil }
func (t *simpleTUN) Events() <-chan tun.Event         { ch := make(chan tun.Event); return ch }
func (t *simpleTUN) BatchSize() int                   { return 1 }

func (t *simpleTUN) Close() error {
	return t.file.Close()
}

func (t *simpleTUN) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	// Read raw IP packet directly
	n, err := t.file.Read(bufs[0][offset:])
	if err != nil {
		return 0, err
	}
	sizes[0] = n
	return 1, nil
}

func (t *simpleTUN) Write(bufs [][]byte, offset int) (int, error) {
	// Write raw IP packet directly
	_, err := t.file.Write(bufs[0][offset:])
	if err != nil {
		return 0, err
	}
	return 1, nil
}

func configureTUN(tunName, addr string) error {
	cmd := exec.Command("ip", "addr", "add", addr+"/15", "dev", tunName)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("ip addr add: %s: %w", string(out), err)
	}
	cmd = exec.Command("ip", "link", "set", tunName, "up")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("ip link set up: %s: %w", string(out), err)
	}
	// Set TUN as DNS interface so systemd-resolved sends queries through it.
	// Use a different IP in the TUN subnet (not the TUN IP itself) to ensure
	// the DNS packets actually traverse the TUN device instead of loopback.
	fakeDNSIP := "198.18.0.2"
	cmd = exec.Command("resolvectl", "dns", tunName, fakeDNSIP)
	if out, err := cmd.CombinedOutput(); err != nil {
		log.Printf("resolvectl dns: %s: %v (non-fatal)", string(out), err)
	}
	cmd = exec.Command("resolvectl", "domain", tunName, "~.")
	if out, err := cmd.CombinedOutput(); err != nil {
		log.Printf("resolvectl domain: %s: %v (non-fatal)", string(out), err)
	}
	return nil
}

func writeTUNHeader(hdr []byte, ipVersion byte) {}
