package logx

import (
	"fmt"
	"runtime/debug"
)

// Error codes follow Appendix B of 企划.md:
//   E-1xxx: UI and local operations
//   E-2xxx: Discovery and connection
//   E-3xxx: Handshake and identity verification
//   E-4xxx: Transfer and verification
//   E-5xxx: Storage and disk
//   E-6xxx: Platform and permissions
const (
	// E-1xxx: UI & local
	ErrInvalidArgument = "E-1001"
	ErrInvalidState    = "E-1002"
	ErrUserCancelled   = "E-1003"
	ErrUIError         = "E-1004"

	// E-2xxx: Discovery & connection
	ErrDiscoveryStartFailed = "E-2001"
	ErrListenFailed         = "E-2002"
	ErrConnectTimeout       = "E-2003"
	ErrConnectFailed        = "E-2004"
	ErrPortBindFailed       = "E-2005"

	// E-3xxx: Handshake & identity verification
	ErrTLSHandshakeFailed  = "E-3001"
	ErrProtocolIncompatible = "E-3002"
	ErrHandshakeTimeout    = "E-3003"
	ErrVerificationRejected = "E-3004"
	ErrSignatureInvalid    = "E-3005"
	ErrRateLimited         = "E-3006"
	ErrKeyChanged          = "E-3007"
	ErrHandshakeProtocol   = "E-3008"

	// E-4xxx: Transfer & checksum
	ErrFrameTooLarge     = "E-4001"
	ErrFrameInvalid      = "E-4002"
	ErrChunkHashMismatch = "E-4003"
	ErrFileHashMismatch  = "E-4004"
	ErrTransferTimeout   = "E-4005"
	ErrTransferFailed    = "E-4006"
	ErrTransferCancelled = "E-4007"
	ErrManifestInvalid   = "E-4008"
	ErrUnsafePath        = "E-4009"

	// E-5xxx: Storage & disk
	ErrInsufficientSpace = "E-5001"
	ErrFileSizeLimit     = "E-5002"
	ErrDiskWriteFailed   = "E-5003"
	ErrDiskReadFailed    = "E-5004"
	ErrStoreFailed       = "E-5005"
	ErrPreallocateFailed = "E-5006"

	// E-6xxx: Platform & permissions
	ErrKeyStoreFailed     = "E-6001"
	ErrPermissionDenied   = "E-6002"
	ErrNetworkEnumFailed  = "E-6003"
)

// AppError is a structured application error with a unique error code,
// a user-understandable message, an actionable suggestion, and stack trace.
type AppError struct {
	Code       string
	Message    string
	Suggestion string
	Cause      error
	Stack      string
}

// NewError creates a new AppError capturing the current call stack.
func NewError(code, message, suggestion string, cause error) *AppError {
	return &AppError{
		Code:       code,
		Message:    message,
		Suggestion: suggestion,
		Cause:      cause,
		Stack:      string(debug.Stack()),
	}
}

func (e *AppError) Error() string {
	if e == nil {
		return ""
	}
	if e.Cause != nil {
		return fmt.Sprintf("[%s] %s (%v)", e.Code, e.Message, e.Cause)
	}
	return fmt.Sprintf("[%s] %s", e.Code, e.Message)
}

func (e *AppError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}
