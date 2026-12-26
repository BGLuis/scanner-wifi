package dot11

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
)

const (
	TypeMgmt = 0
	TypeCtrl = 1
	TypeData = 2

	SubtypeBeacon      = 8
	SubtypeAction      = 13
	SubtypeActionNoAck = 14

	SubtypeNDPA = 5 // Control subtype 5 = VHT/HE NDP Announcement
)

var ErrTruncatedFrame = errors.New("802.11 frame truncated")

type MAC [6]byte

func (m MAC) String() string {
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", m[0], m[1], m[2], m[3], m[4], m[5])
}

func (m MAC) IsZero() bool {
	return m == MAC{}
}

func ParseMAC(s string) (MAC, error) {
	hw, err := net.ParseMAC(s)
	if err != nil {
		return MAC{}, err
	}
	if len(hw) != 6 {
		return MAC{}, fmt.Errorf("invalid MAC length: %d", len(hw))
	}
	var m MAC
	copy(m[:], hw)
	return m, nil
}

type Frame struct {
	Type      uint8
	Subtype   uint8
	ToDS      bool
	FromDS    bool
	Protected bool
	Order     bool

	Addr1    MAC
	Addr2    MAC
	Addr3    MAC
	BSSID    MAC
	HasAddr2 bool
	HasAddr3 bool
	HasBSSID bool

	HeaderLen int
	Payload   []byte
}

func (f Frame) IsBeacon() bool {
	return f.Type == TypeMgmt && f.Subtype == SubtypeBeacon
}

func (f Frame) IsAction() bool {
	return f.Type == TypeMgmt && f.Subtype == SubtypeAction
}

func (f Frame) IsActionNoAck() bool {
	return f.Type == TypeMgmt && f.Subtype == SubtypeActionNoAck
}

func (f Frame) IsNDPA() bool {
	return f.Type == TypeCtrl && f.Subtype == SubtypeNDPA
}

func ParseFrame(raw []byte, hasFCS bool) (Frame, error) {
	if hasFCS {
		if len(raw) < 4 {
			return Frame{}, ErrTruncatedFrame
		}
		raw = raw[:len(raw)-4]
	}
	if len(raw) < 10 {
		return Frame{}, ErrTruncatedFrame
	}

	fc := binary.LittleEndian.Uint16(raw[0:2])
	f := Frame{
		Type:      uint8((fc >> 2) & 0x3),
		Subtype:   uint8((fc >> 4) & 0xF),
		ToDS:      (fc>>8)&1 == 1,
		FromDS:    (fc>>9)&1 == 1,
		Protected: (fc>>14)&1 == 1,
		Order:     (fc>>15)&1 == 1,
	}

	copy(f.Addr1[:], raw[4:10])
	if len(raw) >= 16 {
		copy(f.Addr2[:], raw[10:16])
		f.HasAddr2 = true
	}
	if f.Type != TypeCtrl && len(raw) >= 22 {
		copy(f.Addr3[:], raw[16:22])
		f.HasAddr3 = true
	}

	switch f.Type {
	case TypeMgmt:
		if f.HasAddr3 {
			f.BSSID = f.Addr3
			f.HasBSSID = true
		}
		hdrLen := 24
		// IEEE 802.11: Order=1 on Management frames indicates a 4-byte HT Control field,
		// commonly present in 802.11ac/ax Action No Ack frames.
		if f.Order {
			hdrLen += 4
		}
		if len(raw) >= hdrLen {
			f.HeaderLen = hdrLen
			f.Payload = raw[hdrLen:]
		}
	case TypeData:
		switch {
		case !f.ToDS && !f.FromDS && f.HasAddr3:
			f.BSSID = f.Addr3
			f.HasBSSID = true
		case !f.ToDS && f.FromDS && f.HasAddr2:
			f.BSSID = f.Addr2
			f.HasBSSID = true
		case f.ToDS && !f.FromDS:
			f.BSSID = f.Addr1
			f.HasBSSID = true
		}
		hdrLen := 24
		if f.ToDS && f.FromDS {
			hdrLen += 6
		}
		if f.Subtype&0x08 != 0 { // QoS Data
			hdrLen += 2
		}
		if f.Order {
			hdrLen += 4
		}
		if len(raw) >= hdrLen {
			f.HeaderLen = hdrLen
			f.Payload = raw[hdrLen:]
		}
	}

	return f, nil
}
