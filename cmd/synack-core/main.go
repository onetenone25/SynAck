// Command synack-core builds a cross-platform C-ABI shared library
// (synack_core.dll on Windows, libsynack_core.so on Linux/Android) consumed by
// the Flutter UI via dart:ffi.
package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"encoding/json"
	"sync"
	"unsafe"

	"synack/internal/bridge"
)

var (
	mu   sync.Mutex
	inst *bridge.Bridge
)

//export SynAckInit
func SynAckInit(dataDir *C.char) *C.char {
	mu.Lock()
	defer mu.Unlock()
	if inst != nil {
		return C.CString(`{"ok":true}`)
	}
	dir := ""
	if dataDir != nil {
		dir = C.GoString(dataDir)
	}
	b, err := bridge.New(dir)
	if err != nil {
		raw, _ := json.Marshal(bridge.Envelope{OK: false, Error: err.Error()})
		return C.CString(string(raw))
	}
	inst = b
	return C.CString(`{"ok":true}`)
}

//export SynAckCall
func SynAckCall(reqJSON *C.char) *C.char {
	mu.Lock()
	b := inst
	mu.Unlock()
	if b == nil {
		return C.CString(`{"ok":false,"error":"SynAck core not initialized"}`)
	}
	req := ""
	if reqJSON != nil {
		req = C.GoString(reqJSON)
	}
	return C.CString(b.Handle(req))
}

//export SynAckPollEvent
func SynAckPollEvent(timeoutMs C.int) *C.char {
	mu.Lock()
	b := inst
	mu.Unlock()
	if b == nil {
		return C.CString("")
	}
	return C.CString(b.PollEvent(int(timeoutMs)))
}

//export SynAckShutdown
func SynAckShutdown() {
	mu.Lock()
	b := inst
	inst = nil
	mu.Unlock()
	if b != nil {
		_ = b.Close()
	}
}

//export SynAckFree
func SynAckFree(ptr *C.char) {
	if ptr != nil {
		C.free(unsafe.Pointer(ptr))
	}
}

func main() {}
