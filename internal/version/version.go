package version

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	// AppName is the application name.
	AppName = "SynAck"
	// AppVersion is the current application release version.
	AppVersion = "0.1.0-mvp"
	// ProtocolVersion follows Major.Minor.Patch per Section 13 of 企划.md.
	// Major mismatch => incompatible; Minor/Patch mismatch => interoperable.
	ProtocolVersion = "1.0.0"
)

// SemVer represents a parsed Major.Minor.Patch version.
type SemVer struct {
	Major int
	Minor int
	Patch int
}

// ParseSemVer parses a "Major.Minor.Patch" string.
func ParseSemVer(s string) (SemVer, error) {
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) != 3 {
		return SemVer{}, fmt.Errorf("invalid semver %q", s)
	}
	maj, err := strconv.Atoi(parts[0])
	if err != nil {
		return SemVer{}, fmt.Errorf("invalid major version in %q: %w", s, err)
	}
	min, err := strconv.Atoi(parts[1])
	if err != nil {
		return SemVer{}, fmt.Errorf("invalid minor version in %q: %w", s, err)
	}
	pat, err := strconv.Atoi(parts[2])
	if err != nil {
		return SemVer{}, fmt.Errorf("invalid patch version in %q: %w", s, err)
	}
	return SemVer{Major: maj, Minor: min, Patch: pat}, nil
}

// CheckProtocolCompatible returns nil if remote protocol version is compatible
// with local ProtocolVersion (same Major), or an explanatory error otherwise.
func CheckProtocolCompatible(remote string) error {
	localV, err := ParseSemVer(ProtocolVersion)
	if err != nil {
		return err
	}
	remoteV, err := ParseSemVer(remote)
	if err != nil {
		return fmt.Errorf("对方协议版本号无法识别 (%q)，请升级到最新版本", remote)
	}
	if localV.Major != remoteV.Major {
		return fmt.Errorf("对方版本与你不兼容（本机协议 %s，对方 %s），请升级", ProtocolVersion, remote)
	}
	return nil
}
