package radiotap

import (
	"encoding/binary"
	"errors"
	"reflect"
	"testing"
)

func TestParseSimpleHeader(t *testing.T) {
	// TSFT (8B) + Flags (1B) + Channel (pad 1B + 4B) + Signal (1B) = 15B payload, +8B header = 23B
	buf := make([]byte, 23)
	buf[0] = 0 // version
	binary.LittleEndian.PutUint16(buf[2:4], uint16(len(buf)))
	present := uint32((1 << bitTSFT) | (1 << bitFlags) | (1 << bitChannel) | (1 << bitDBMAntSignal))
	binary.LittleEndian.PutUint32(buf[4:8], present)

	binary.LittleEndian.PutUint64(buf[8:16], 0x1122334455667788)
	buf[16] = flagFCS
	// buf[17] is 1-byte alignment padding for Channel (align 2)
	binary.LittleEndian.PutUint16(buf[18:20], 5240)
	binary.LittleEndian.PutUint16(buf[20:22], 0x0140)
	sig := int8(-54)
	buf[22] = byte(sig)

	h, err := Parse(buf)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if h.HeaderLen != 23 {
		t.Fatalf("HeaderLen = %d, want 23", h.HeaderLen)
	}
	if h.TSFT != 0x1122334455667788 {
		t.Fatalf("TSFT = %#x, want 0x1122334455667788", h.TSFT)
	}
	if !h.HasFCS() || h.BadFCS() {
		t.Fatalf("FCS flags = %#x, want HasFCS=true BadFCS=false", h.Flags)
	}
	if h.ChannelFreq != 5240 || h.ChannelFlags != 0x0140 {
		t.Fatalf("Channel = (%d, %#x), want (5240, 0x0140)", h.ChannelFreq, h.ChannelFlags)
	}
	if !h.HasSignal || h.SignalDBm != -54 {
		t.Fatalf("Signal = (%v, %d), want (true, -54)", h.HasSignal, h.SignalDBm)
	}
	if len(h.ChainSignals) != 0 {
		t.Fatalf("ChainSignals = %v, want empty", h.ChainSignals)
	}
}

func TestParseAlignmentAndExtendedChains(t *testing.T) {
	// 3 present words: 4 fixed + 12 presents = 16 bytes
	// Word 0: TSFT (8B @16..23) + Flags (1B @24) + Signal (1B @25) + Channel (align 2 @26..29) + Antenna (1B @30)
	// Wait: bit order is 0(TSFT),1(Flags),3(Channel),5(Signal),11(Antenna)
	//   off=16 -> TSFT @16..23
	//   off=24 -> Flags @24
	//   off=25 -> pad 1 -> Channel @26..29
	//   off=30 -> Signal @30
	//   off=31 -> Antenna @31
	// Word 1: Signal (1B @32) + Antenna (1B @33)
	// Word 2: Signal (1B @34) + Antenna (1B @35)
	buf := make([]byte, 36)
	binary.LittleEndian.PutUint16(buf[2:4], uint16(len(buf)))

	w0 := uint32((1 << bitTSFT) | (1 << bitFlags) | (1 << bitChannel) | (1 << bitDBMAntSignal) | (1 << bitAntenna) | (1 << bitExt))
	w1 := uint32((1 << bitDBMAntSignal) | (1 << bitAntenna) | (1 << bitExt))
	w2 := uint32((1 << bitDBMAntSignal) | (1 << bitAntenna))
	binary.LittleEndian.PutUint32(buf[4:8], w0)
	binary.LittleEndian.PutUint32(buf[8:12], w1)
	binary.LittleEndian.PutUint32(buf[12:16], w2)

	binary.LittleEndian.PutUint64(buf[16:24], 999)
	buf[24] = 0
	buf[25] = 0xAA // pad ignored
	binary.LittleEndian.PutUint16(buf[26:28], 2412)
	binary.LittleEndian.PutUint16(buf[28:30], 0x00C0)
	sig0, sig1, sig2 := int8(-48), int8(-50), int8(-53)
	buf[30] = byte(sig0)
	buf[31] = 0
	buf[32] = byte(sig1)
	buf[33] = 0
	buf[34] = byte(sig2)
	buf[35] = 1

	h, err := Parse(buf)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if h.ChannelFreq != 2412 {
		t.Fatalf("ChannelFreq = %d, want 2412", h.ChannelFreq)
	}
	if !h.HasSignal || h.SignalDBm != -48 {
		t.Fatalf("Signal = (%v, %d), want (true, -48)", h.HasSignal, h.SignalDBm)
	}
	wantChains := []int8{-50, -53}
	if !reflect.DeepEqual(h.ChainSignals, wantChains) {
		t.Fatalf("ChainSignals = %v, want %v", h.ChainSignals, wantChains)
	}
}

func TestParseVendorNamespacePreservesHeaderLen(t *testing.T) {
	buf := make([]byte, 20)
	binary.LittleEndian.PutUint16(buf[2:4], 16)
	binary.LittleEndian.PutUint32(buf[4:8], (1<<bitFlags)|(1<<bitVendorNS))

	h, err := Parse(buf)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if h.HeaderLen != 16 {
		t.Fatalf("HeaderLen = %d, want 16", h.HeaderLen)
	}
}

func TestParseInvalidHeaders(t *testing.T) {
	if _, err := Parse([]byte{0, 0, 8}); !errors.Is(err, ErrTruncated) {
		t.Fatalf("short buf err = %v, want ErrTruncated", err)
	}
	badVer := make([]byte, 8)
	badVer[0] = 1
	binary.LittleEndian.PutUint16(badVer[2:4], 8)
	if _, err := Parse(badVer); !errors.Is(err, ErrInvalidVersion) {
		t.Fatalf("bad version err = %v, want ErrInvalidVersion", err)
	}
	badLen := make([]byte, 8)
	binary.LittleEndian.PutUint16(badLen[2:4], 4)
	if _, err := Parse(badLen); !errors.Is(err, ErrInvalidLength) {
		t.Fatalf("bad len err = %v, want ErrInvalidLength", err)
	}
	trunc := make([]byte, 8)
	binary.LittleEndian.PutUint16(trunc[2:4], 16)
	if _, err := Parse(trunc); !errors.Is(err, ErrTruncated) {
		t.Fatalf("truncated len err = %v, want ErrTruncated", err)
	}
}
