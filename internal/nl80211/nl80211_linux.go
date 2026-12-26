//go:build linux

package nl80211

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"syscall"
	"unsafe"
)

// Constants from /usr/include/linux/nl80211.h.
const (
	genlIDCtrl       = 0x10
	ctrlCmdGetFamily = 3
	ctrlAttrFamID    = 1
	ctrlAttrFamName  = 2

	cmdGetWiphy     = 1
	cmdSetWiphy     = 2
	cmdGetInterface = 5
	cmdSetInterface = 6
	cmdSetChannel   = 65

	attrWiphy            = 1
	attrWiphyName        = 2
	attrIfindex          = 3
	attrIftype           = 5
	attrWiphyBands       = 22
	attrSupportedIftypes = 32
	attrWiphyFreq        = 38
	attrChannelWidth     = 159
	attrCenterFreq1      = 160
	attrSplitWiphyDump   = 174

	IftypeStation = 2
	IftypeMonitor = 6

	chanWidth20NoHT = 0
	chanWidth20     = 1
	chanWidth40     = 2
	chanWidth80     = 3
	chanWidth160    = 5

	nlmsgError = 2
	nlmsgDone  = 3
	nlmFReq    = 1
	nlmFAck    = 4
	nlmFDump   = 0x300
)

type BandInfo struct {
	Name        string
	ActiveFreqs int
	MinFreqMHz  uint32
	MaxFreqMHz  uint32
	HT          bool
	VHT         bool
	HE          bool
}

type DeviceInfo struct {
	Interface      string
	Ifindex        int
	Wiphy          uint32
	WiphyName      string
	IfType         uint32
	IfTypeName     string
	CurrentFreqMHz uint32
	SupportedModes []string
	Bands          []BandInfo
}

func (d *DeviceInfo) SupportsMonitor() bool {
	for _, m := range d.SupportedModes {
		if m == "MONITOR" {
			return true
		}
	}
	return false
}

var iftypeNames = map[uint32]string{
	1:  "ADHOC",
	2:  "STATION",
	3:  "AP",
	4:  "AP_VLAN",
	5:  "WDS",
	6:  "MONITOR",
	7:  "MESH_POINT",
	8:  "P2P_CLIENT",
	9:  "P2P_GO",
	10: "P2P_DEVICE",
	11: "OCB",
	12: "NAN",
}

var bandNames = map[uint16]string{
	0: "2.4GHz",
	1: "5GHz",
	2: "60GHz",
	3: "6GHz",
	4: "S1G",
}

func pad4(n int) int {
	return (n + 3) &^ 3
}

func appendNLAttr(dst []byte, attrType uint16, payload []byte) []byte {
	length := uint16(4 + len(payload))
	var hdr [4]byte
	binary.LittleEndian.PutUint16(hdr[0:2], length)
	binary.LittleEndian.PutUint16(hdr[2:4], attrType)
	dst = append(dst, hdr[:]...)
	dst = append(dst, payload...)
	for i := len(payload); i < pad4(len(payload)); i++ {
		dst = append(dst, 0)
	}
	return dst
}

func appendNLAttrU32(dst []byte, attrType uint16, val uint32) []byte {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], val)
	return appendNLAttr(dst, attrType, b[:])
}

func parseNLAttrs(data []byte) map[uint16][][]byte {
	attrs := make(map[uint16][][]byte)
	for i := 0; i+4 <= len(data); {
		length := int(binary.LittleEndian.Uint16(data[i : i+2]))
		attrType := binary.LittleEndian.Uint16(data[i+2:i+4]) & 0x3FFF
		if length < 4 || i+length > len(data) {
			break
		}
		attrs[attrType] = append(attrs[attrType], data[i+4:i+length])
		i += pad4(length)
	}
	return attrs
}

type genlClient struct {
	fd    int
	famID uint16
	seq   uint32
}

func openClient() (*genlClient, error) {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW, syscall.NETLINK_GENERIC)
	if err != nil {
		return nil, err
	}
	sa := &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}
	if err := syscall.Bind(fd, sa); err != nil {
		_ = syscall.Close(fd)
		return nil, err
	}
	c := &genlClient{fd: fd}
	famID, err := c.resolveFamily("nl80211")
	if err != nil {
		_ = syscall.Close(fd)
		return nil, err
	}
	c.famID = famID
	return c, nil
}

func (c *genlClient) close() {
	_ = syscall.Close(c.fd)
}

func (c *genlClient) sendMsg(msgType uint16, flags uint16, cmd uint8, attrs []byte) (uint32, error) {
	c.seq++
	totalLen := 16 + 4 + len(attrs)
	buf := make([]byte, totalLen)
	binary.LittleEndian.PutUint32(buf[0:4], uint32(totalLen))
	binary.LittleEndian.PutUint16(buf[4:6], msgType)
	binary.LittleEndian.PutUint16(buf[6:8], flags)
	binary.LittleEndian.PutUint32(buf[8:12], c.seq)
	// genlmsghdr
	buf[16] = cmd
	buf[17] = 1 // version
	copy(buf[20:], attrs)
	sa := &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}
	for {
		err := syscall.Sendto(c.fd, buf, 0, sa)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return 0, err
		}
		break
	}
	return c.seq, nil
}

func (c *genlClient) recvMsgs(wantDump bool) ([][]byte, error) {
	buf := make([]byte, 131072)
	var out [][]byte
	for {
		n, _, err := syscall.Recvfrom(c.fd, buf, 0)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for off := 0; off+16 <= n; {
			msgLen := int(binary.LittleEndian.Uint32(buf[off : off+4]))
			msgType := binary.LittleEndian.Uint16(buf[off+4 : off+6])
			if msgLen < 16 || off+msgLen > n {
				break
			}
			switch msgType {
			case nlmsgDone:
				return out, nil
			case nlmsgError:
				if msgLen >= 20 {
					errno := int32(binary.LittleEndian.Uint32(buf[off+16 : off+20]))
					if errno != 0 {
						return nil, syscall.Errno(-errno)
					}
				}
				return out, nil
			default:
				cp := make([]byte, msgLen)
				copy(cp, buf[off:off+msgLen])
				out = append(out, cp)
				if !wantDump {
					return out, nil
				}
			}
			off += pad4(msgLen)
		}
		if !wantDump {
			return out, nil
		}
	}
}

func (c *genlClient) resolveFamily(name string) (uint16, error) {
	attrs := appendNLAttr(nil, ctrlAttrFamName, append([]byte(name), 0))
	if _, err := c.sendMsg(genlIDCtrl, nlmFReq, ctrlCmdGetFamily, attrs); err != nil {
		return 0, err
	}
	msgs, err := c.recvMsgs(false)
	if err != nil {
		return 0, err
	}
	if len(msgs) == 0 || len(msgs[0]) < 20 {
		return 0, errors.New("nl80211 family not found")
	}
	parsed := parseNLAttrs(msgs[0][20:])
	vals, ok := parsed[ctrlAttrFamID]
	if !ok || len(vals[0]) < 2 {
		return 0, errors.New("missing nl80211 family id")
	}
	return binary.LittleEndian.Uint16(vals[0]), nil
}

func (c *genlClient) getInterface(ifindex int) (wiphy uint32, iftype uint32, freq uint32, err error) {
	attrs := appendNLAttrU32(nil, attrIfindex, uint32(ifindex))
	if _, err = c.sendMsg(c.famID, nlmFReq, cmdGetInterface, attrs); err != nil {
		return 0, 0, 0, err
	}
	msgs, err := c.recvMsgs(false)
	if err != nil {
		return 0, 0, 0, err
	}
	if len(msgs) == 0 || len(msgs[0]) < 20 {
		return 0, 0, 0, errors.New("empty GET_INTERFACE reply")
	}
	parsed := parseNLAttrs(msgs[0][20:])
	if v, ok := parsed[attrWiphy]; ok && len(v[0]) >= 4 {
		wiphy = binary.LittleEndian.Uint32(v[0])
	}
	if v, ok := parsed[attrIftype]; ok && len(v[0]) >= 4 {
		iftype = binary.LittleEndian.Uint32(v[0])
	}
	if v, ok := parsed[attrWiphyFreq]; ok && len(v[0]) >= 4 {
		freq = binary.LittleEndian.Uint32(v[0])
	}
	return wiphy, iftype, freq, nil
}

func Inspect(ifaceName string) (*DeviceInfo, error) {
	iface, err := net.InterfaceByName(ifaceName)
	if err != nil {
		return nil, err
	}
	c, err := openClient()
	if err != nil {
		return nil, err
	}
	defer c.close()

	wiphy, iftype, freq, err := c.getInterface(iface.Index)
	if err != nil {
		return nil, err
	}

	info := &DeviceInfo{
		Interface:      ifaceName,
		Ifindex:        iface.Index,
		Wiphy:          wiphy,
		IfType:         iftype,
		IfTypeName:     iftypeNames[iftype],
		CurrentFreqMHz: freq,
	}
	if info.IfTypeName == "" {
		info.IfTypeName = fmt.Sprintf("UNKNOWN(%d)", iftype)
	}

	attrs := appendNLAttrU32(nil, attrWiphy, wiphy)
	attrs = appendNLAttr(attrs, attrSplitWiphyDump, nil)
	if _, err := c.sendMsg(c.famID, nlmFReq|nlmFDump, cmdGetWiphy, attrs); err != nil {
		return nil, err
	}
	msgs, err := c.recvMsgs(true)
	if err != nil {
		return nil, err
	}

	modeSet := make(map[string]bool)
	bandMap := make(map[uint16]*BandInfo)
	bandFreqs := make(map[uint16]map[uint32]bool)

	for _, msg := range msgs {
		if len(msg) < 20 {
			continue
		}
		wattrs := parseNLAttrs(msg[20:])
		if v, ok := wattrs[attrWiphyName]; ok && len(v[0]) > 0 {
			info.WiphyName = strings.TrimRight(string(v[0]), "\x00")
		}
		if v, ok := wattrs[attrSupportedIftypes]; ok {
			nested := parseNLAttrs(v[0])
			for k := range nested {
				name := iftypeNames[uint32(k)]
				if name == "" {
					name = fmt.Sprintf("TYPE_%d", k)
				}
				modeSet[name] = true
			}
		}
		if v, ok := wattrs[attrWiphyBands]; ok {
			for bidx, blist := range parseNLAttrs(v[0]) {
				bi := bandMap[bidx]
				if bi == nil {
					name := bandNames[bidx]
					if name == "" {
						name = fmt.Sprintf("Band%d", bidx)
					}
					bi = &BandInfo{Name: name}
					bandMap[bidx] = bi
					bandFreqs[bidx] = make(map[uint32]bool)
				}
				for _, bdata := range blist {
					ba := parseNLAttrs(bdata)
					if _, ok := ba[4]; ok { // NL80211_BAND_ATTR_HT_CAPA
						bi.HT = true
					}
					if _, ok := ba[8]; ok { // NL80211_BAND_ATTR_VHT_CAPA
						bi.VHT = true
					}
					if iftd, ok := ba[9]; ok { // NL80211_BAND_ATTR_IFTYPE_DATA
						for _, list := range iftd {
							for _, entry := range parseNLAttrs(list) {
								for _, edata := range entry {
									ea := parseNLAttrs(edata)
									// 2 = NL80211_BAND_IFTYPE_ATTR_HE_CAP_MAC
									if _, hasHE := ea[2]; hasHE {
										bi.HE = true
									}
								}
							}
						}
					}
					if flist, ok := ba[1]; ok {
						for _, fbytes := range flist {
							for _, fitem := range parseNLAttrs(fbytes) {
								for _, fi := range fitem {
									fa := parseNLAttrs(fi)
									// attr 3 = NL80211_FREQUENCY_ATTR_DISABLED
									if _, disabled := fa[3]; disabled {
										continue
									}
									if fv, ok := fa[1]; ok && len(fv[0]) >= 4 {
										bandFreqs[bidx][binary.LittleEndian.Uint32(fv[0])] = true
									}
								}
							}
						}
					}
				}
			}
		}
	}

	for m := range modeSet {
		info.SupportedModes = append(info.SupportedModes, m)
	}
	sort.Strings(info.SupportedModes)

	var bidxs []int
	for k := range bandMap {
		bidxs = append(bidxs, int(k))
	}
	sort.Ints(bidxs)
	for _, k := range bidxs {
		bi := bandMap[uint16(k)]
		freqs := bandFreqs[uint16(k)]
		bi.ActiveFreqs = len(freqs)
		for f := range freqs {
			if bi.MinFreqMHz == 0 || f < bi.MinFreqMHz {
				bi.MinFreqMHz = f
			}
			if f > bi.MaxFreqMHz {
				bi.MaxFreqMHz = f
			}
		}
		info.Bands = append(info.Bands, *bi)
	}

	return info, nil
}

type ifreqFlags struct {
	name  [16]byte
	flags uint16
	pad   [22]byte
}

func setInterfaceUp(ifaceName string, up bool) error {
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM, 0)
	if err != nil {
		return err
	}
	defer func() { _ = syscall.Close(fd) }()

	var ifr ifreqFlags
	copy(ifr.name[:], ifaceName)

	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), syscall.SIOCGIFFLAGS, uintptr(unsafe.Pointer(&ifr)))
	if errno != 0 {
		return errno
	}
	if up {
		ifr.flags |= syscall.IFF_UP
	} else {
		ifr.flags &^= syscall.IFF_UP
	}
	_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), syscall.SIOCSIFFLAGS, uintptr(unsafe.Pointer(&ifr)))
	if errno != 0 {
		return errno
	}
	return nil
}

func setInterfaceType(c *genlClient, ifindex int, iftype uint32) error {
	attrs := appendNLAttrU32(nil, attrIfindex, uint32(ifindex))
	attrs = appendNLAttrU32(attrs, attrIftype, iftype)
	if _, err := c.sendMsg(c.famID, nlmFReq|nlmFAck, cmdSetInterface, attrs); err != nil {
		return err
	}
	_, err := c.recvMsgs(false)
	return err
}

func SetMonitorMode(ifaceName string) (uint32, error) {
	iface, err := net.InterfaceByName(ifaceName)
	if err != nil {
		return 0, err
	}
	c, err := openClient()
	if err != nil {
		return 0, err
	}
	defer c.close()

	_, prevType, _, err := c.getInterface(iface.Index)
	if err != nil {
		return 0, err
	}
	if prevType == IftypeMonitor {
		if err := setInterfaceUp(ifaceName, true); err != nil {
			return prevType, err
		}
		return prevType, nil
	}

	if err := setInterfaceUp(ifaceName, false); err != nil {
		return prevType, err
	}
	if err := setInterfaceType(c, iface.Index, IftypeMonitor); err != nil {
		_ = setInterfaceUp(ifaceName, true)
		return prevType, err
	}
	if err := setInterfaceUp(ifaceName, true); err != nil {
		return prevType, err
	}
	return prevType, nil
}

func RestoreMode(ifaceName string, iftype uint32) error {
	if iftype == 0 {
		iftype = IftypeStation
	}
	iface, err := net.InterfaceByName(ifaceName)
	if err != nil {
		return err
	}
	c, err := openClient()
	if err != nil {
		return err
	}
	defer c.close()

	if err := setInterfaceUp(ifaceName, false); err != nil {
		return err
	}
	if err := setInterfaceType(c, iface.Index, iftype); err != nil {
		return err
	}
	return setInterfaceUp(ifaceName, true)
}

func ChannelToFreq(channel int) (int, error) {
	switch {
	case channel >= 1 && channel <= 13:
		return 2407 + channel*5, nil
	case channel == 14:
		return 2484, nil
	case channel >= 36 && channel <= 177:
		return 5000 + channel*5, nil
	default:
		return 0, fmt.Errorf("unsupported Wi-Fi channel %d (valid: 1-14, 36-177)", channel)
	}
}

func DefaultCenterFreq(channel, freq, widthMHz int) (int, uint32, error) {
	switch widthMHz {
	case 20:
		return freq, chanWidth20, nil
	case 40:
		if channel <= 14 {
			if channel <= 7 {
				return freq + 10, chanWidth40, nil
			}
			return freq - 10, chanWidth40, nil
		}
		if ((channel - 36) / 4) % 2 == 0 {
			return freq + 10, chanWidth40, nil
		}
		return freq - 10, chanWidth40, nil
	case 80:
		blocks := []struct{ lo, hi, center int }{
			{36, 48, 5210},
			{52, 64, 5290},
			{100, 112, 5530},
			{116, 128, 5610},
			{132, 144, 5690},
			{149, 161, 5775},
		}
		for _, b := range blocks {
			if channel >= b.lo && channel <= b.hi {
				return b.center, chanWidth80, nil
			}
		}
		return 0, 0, fmt.Errorf("no default 80MHz center frequency for channel %d; pass -center-freq", channel)
	case 160:
		switch {
		case channel >= 36 && channel <= 64:
			return 5250, chanWidth160, nil
		case channel >= 100 && channel <= 128:
			return 5570, chanWidth160, nil
		default:
			return 0, 0, fmt.Errorf("no default 160MHz center frequency for channel %d; pass -center-freq", channel)
		}
	default:
		return 0, 0, fmt.Errorf("unsupported channel width %d MHz (valid: 20, 40, 80, 160)", widthMHz)
	}
}

func SetChannel(ifaceName string, channel, widthMHz, centerFreqOverride int) error {
	freq, err := ChannelToFreq(channel)
	if err != nil {
		return err
	}
	center, cw, err := DefaultCenterFreq(channel, freq, widthMHz)
	if err != nil {
		if centerFreqOverride == 0 {
			return err
		}
		switch widthMHz {
		case 40:
			cw = chanWidth40
		case 80:
			cw = chanWidth80
		case 160:
			cw = chanWidth160
		default:
			cw = chanWidth20
		}
	}
	if centerFreqOverride > 0 {
		center = centerFreqOverride
	}

	iface, err := net.InterfaceByName(ifaceName)
	if err != nil {
		return err
	}
	c, err := openClient()
	if err != nil {
		return err
	}
	defer c.close()

	send := func(cmd uint8, cwVal uint32) error {
		attrs := appendNLAttrU32(nil, attrIfindex, uint32(iface.Index))
		attrs = appendNLAttrU32(attrs, attrWiphyFreq, uint32(freq))
		attrs = appendNLAttrU32(attrs, attrChannelWidth, cwVal)
		if cwVal != chanWidth20NoHT {
			attrs = appendNLAttrU32(attrs, attrCenterFreq1, uint32(center))
		}
		if _, err := c.sendMsg(c.famID, nlmFReq|nlmFAck, cmd, attrs); err != nil {
			return err
		}
		_, err := c.recvMsgs(false)
		return err
	}

	err = send(cmdSetChannel, cw)
	if err != nil && cw == chanWidth20 {
		// Some drivers prefer 20_NOHT when locking a monitor interface.
		err = send(cmdSetChannel, chanWidth20NoHT)
	}
	if err != nil {
		err = send(cmdSetWiphy, cw)
	}
	return err
}
