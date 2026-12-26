//go:build linux

package nl80211

import (
	"testing"
)

func TestNLAttrRoundTripAndPadding(t *testing.T) {
	var buf []byte
	buf = appendNLAttr(buf, attrWiphyName, []byte("phy0\x00")) // 5B payload -> padded to 8B
	buf = appendNLAttrU32(buf, attrIfindex, 7)

	if len(buf) != 4+8+4+4 {
		t.Fatalf("encoded len = %d, want 20", len(buf))
	}
	parsed := parseNLAttrs(buf)
	if got := string(parsed[attrWiphyName][0]); got != "phy0\x00" {
		t.Fatalf("wiphyName = %q, want %q", got, "phy0\\x00")
	}
	if len(parsed[attrIfindex][0]) != 4 || parsed[attrIfindex][0][0] != 7 {
		t.Fatalf("ifindex = %v, want 7", parsed[attrIfindex][0])
	}
}

func TestChannelToFreq(t *testing.T) {
	cases := []struct {
		ch   int
		want int
	}{
		{1, 2412},
		{6, 2437},
		{13, 2472},
		{14, 2484},
		{36, 5180},
		{48, 5240},
		{149, 5745},
		{165, 5825},
	}
	for _, tc := range cases {
		got, err := ChannelToFreq(tc.ch)
		if err != nil || got != tc.want {
			t.Fatalf("ChannelToFreq(%d) = (%d, %v), want (%d, nil)", tc.ch, got, err, tc.want)
		}
	}
	if _, err := ChannelToFreq(0); err == nil {
		t.Fatal("expected error for channel 0")
	}
	if _, err := ChannelToFreq(200); err == nil {
		t.Fatal("expected error for channel 200")
	}
}

func TestDefaultCenterFreq(t *testing.T) {
	c20, w20, err := DefaultCenterFreq(48, 5240, 20)
	if err != nil || c20 != 5240 || w20 != chanWidth20 {
		t.Fatalf("20MHz ch48 = (%d, %d, %v)", c20, w20, err)
	}
	c40, w40, err := DefaultCenterFreq(44, 5220, 40)
	if err != nil || c40 != 5230 || w40 != chanWidth40 {
		t.Fatalf("40MHz ch44 = (%d, %d, %v)", c40, w40, err)
	}
	c80, w80, err := DefaultCenterFreq(48, 5240, 80)
	if err != nil || c80 != 5210 || w80 != chanWidth80 {
		t.Fatalf("80MHz ch48 = (%d, %d, %v)", c80, w80, err)
	}
	if _, _, err := DefaultCenterFreq(165, 5825, 80); err == nil {
		t.Fatal("expected error for 80MHz on ch165")
	}
}
