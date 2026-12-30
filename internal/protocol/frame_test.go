package protocol

import (
	"bytes"
	"testing"
)

func TestFrameRoundTripJSONAndBinary(t *testing.T) {
	var buf bytes.Buffer
	wantOpen := OpenPayload{FileID: 7, Offset: 4 * 1024 * 1024, Length: 4 * 1024 * 1024}
	if err := WriteJSON(&buf, MsgOpen, wantOpen); err != nil {
		t.Fatalf("WriteJSON failed: %v", err)
	}

	rawChunk := bytes.Repeat([]byte{0xAB}, 1024)
	if err := WriteFrame(&buf, MsgData, FlagBinary, EncodeDataPayload(7, 4096, rawChunk)); err != nil {
		t.Fatalf("WriteFrame binary failed: %v", err)
	}

	var gotOpen OpenPayload
	if err := ReadJSON(&buf, MsgOpen, &gotOpen); err != nil {
		t.Fatalf("ReadJSON failed: %v", err)
	}
	if gotOpen != wantOpen {
		t.Fatalf("got %+v, want %+v", gotOpen, wantOpen)
	}

	f, err := ReadFrame(&buf)
	if err != nil {
		t.Fatalf("ReadFrame failed: %v", err)
	}
	if f.Type != MsgData || f.Flags != FlagBinary {
		t.Fatalf("unexpected frame header: type=0x%x flags=0x%x", f.Type, f.Flags)
	}
	fid, off, data, err := DecodeDataPayload(f.Payload)
	if err != nil {
		t.Fatalf("DecodeDataPayload failed: %v", err)
	}
	if fid != 7 || off != 4096 || !bytes.Equal(data, rawChunk) {
		t.Fatalf("decoded data mismatch: fid=%d off=%d len=%d", fid, off, len(data))
	}
}
