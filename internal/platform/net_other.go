//go:build !android

package platform

import "os"

func enumerateRawInterfaceAddrs() ([]rawInterfaceAddr, error) {
	return enumerateViaStdNet()
}

func defaultDeviceNamePlatform() string {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "SynAck-Device"
	}
	return name
}
