package radiotap

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	minHeaderLen = 8

	bitTSFT             = 0
	bitFlags            = 1
	bitRate             = 2
	bitChannel          = 3
	bitFHSS             = 4
	bitDBMAntSignal     = 5
	bitDBMAntNoise      = 6
	bitLockQuality      = 7
	bitTxAttenuation    = 8
	bitDBTxAttenuation  = 9
	bitDBMTxPower       = 10
	bitAntenna          = 11
	bitDBAntSignal      = 12
	bitDBAntNoise       = 13
	bitRXFlags          = 14
	bitTXFlags          = 15
	bitRTSRetries       = 16
	bitDataRetries      = 17
	bitMCS              = 19
	bitAMPDUStatus      = 20
	bitVHT              = 21
	bitTimestamp        = 22
	bitHE               = 23
	bitHEMU             = 24
	bitZeroLenPSDU      = 26
	bitLSIG             = 27
	bitTLV              = 28
	bitRadiotapNS       = 29
	bitVendorNS         = 30
	bitExt              = 31

	flagFCS    = 0x10
	flagBadFCS = 0x40
)

type fieldSpec struct {
	size  int
	align int
}

// Sizes and natural alignments relative to offset 0 of the Radiotap header.
var fieldSpecs = [28]fieldSpec{
	bitTSFT:            {size: 8, align: 8},
	bitFlags:           {size: 1, align: 1},
	bitRate:            {size: 1, align: 1},
	bitChannel:         {size: 4, align: 2},
	bitFHSS:            {size: 2, align: 1},
	bitDBMAntSignal:    {size: 1, align: 1},
	bitDBMAntNoise:     {size: 1, align: 1},
	bitLockQuality:     {size: 2, align: 2},
	bitTxAttenuation:   {size: 2, align: 2},
	bitDBTxAttenuation: {size: 2, align: 2},
	bitDBMTxPower:      {size: 1, align: 1},
	bitAntenna:         {size: 1, align: 1},
	bitDBAntSignal:     {size: 1, align: 1},
	bitDBAntNoise:      {size: 1, align: 1},
	bitRXFlags:         {size: 2, align: 2},
	bitTXFlags:         {size: 2, align: 2},
	bitRTSRetries:      {size: 1, align: 1},
	bitDataRetries:     {size: 1, align: 1},
	bitMCS:             {size: 3, align: 1},
	bitAMPDUStatus:     {size: 8, align: 4},
	bitVHT:             {size: 12, align: 2},
	bitTimestamp:       {size: 12, align: 8},
	bitHE:              {size: 12, align: 2},
	bitHEMU:            {size: 12, align: 2},
	bitZeroLenPSDU:     {size: 1, align: 1},
	bitLSIG:            {size: 4, align: 2},
}

var (
	ErrTruncated      = errors.New("radiotap header truncated")
	ErrInvalidVersion = errors.New("unsupported radiotap version")
	ErrInvalidLength  = errors.New("invalid radiotap header length")
)

type Header struct {
	HeaderLen    uint16
	TSFT         uint64
	Flags        uint8
	ChannelFreq  uint16
	ChannelFlags uint16
	SignalDBm    int8
	HasSignal    bool
	ChainSignals []int8
}

func (h Header) HasFCS() bool {
	return h.Flags&flagFCS != 0
}

func (h Header) BadFCS() bool {
	return h.Flags&flagBadFCS != 0
}

func alignUp(off, align int) int {
	if align <= 1 {
		return off
	}
	rem := off % align
	if rem == 0 {
		return off
	}
	return off + (align - rem)
}

func Parse(pkt []byte) (Header, error) {
	if len(pkt) < minHeaderLen {
		return Header{}, ErrTruncated
	}
	if pkt[0] != 0 {
		return Header{}, fmt.Errorf("%w: %d", ErrInvalidVersion, pkt[0])
	}

	headerLen := binary.LittleEndian.Uint16(pkt[2:4])
	if headerLen < minHeaderLen {
		return Header{}, fmt.Errorf("%w: %d", ErrInvalidLength, headerLen)
	}
	if int(headerLen) > len(pkt) {
		return Header{}, ErrTruncated
	}

	h := Header{HeaderLen: headerLen}

	var presents []uint32
	off := 4
	for {
		if off+4 > int(headerLen) {
			return Header{}, ErrTruncated
		}
		word := binary.LittleEndian.Uint32(pkt[off : off+4])
		presents = append(presents, word)
		off += 4
		if word&(1<<bitExt) == 0 {
			break
		}
	}

	// Stop parsing optional fields cleanly on TLV/Vendor namespaces while keeping
	// HeaderLen intact so the caller can still dissect the 802.11 frame.
	for w, word := range presents {
		if word&(1<<bitTLV) != 0 || word&(1<<bitVendorNS) != 0 {
			break
		}
		for bit := 0; bit <= bitLSIG; bit++ {
			if word&(1<<uint(bit)) == 0 {
				continue
			}
			spec := fieldSpecs[bit]
			if spec.size == 0 {
				// Undefined/reserved bit (18 or 25); stop because size is unknown.
				return h, nil
			}
			off = alignUp(off, spec.align)
			if off+spec.size > int(headerLen) {
				return h, nil
			}
			switch bit {
			case bitTSFT:
				if w == 0 {
					h.TSFT = binary.LittleEndian.Uint64(pkt[off : off+8])
				}
			case bitFlags:
				if w == 0 {
					h.Flags = pkt[off]
				}
			case bitChannel:
				if w == 0 {
					h.ChannelFreq = binary.LittleEndian.Uint16(pkt[off : off+2])
					h.ChannelFlags = binary.LittleEndian.Uint16(pkt[off+2 : off+4])
				}
			case bitDBMAntSignal:
				sig := int8(pkt[off])
				if w == 0 {
					h.SignalDBm = sig
					h.HasSignal = true
				} else {
					h.ChainSignals = append(h.ChainSignals, sig)
				}
			}
			off += spec.size
		}
	}

	return h, nil
}
