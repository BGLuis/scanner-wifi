package dot11

import (
	"encoding/binary"
	"math"
	"testing"
)

type bitWriter struct {
	data   []byte
	bitPos int
}

func (bw *bitWriter) writeLSB(val uint32, width int) {
	for i := 0; i < width; i++ {
		byteIdx := bw.bitPos / 8
		for byteIdx >= len(bw.data) {
			bw.data = append(bw.data, 0)
		}
		bitIdx := uint(bw.bitPos % 8)
		if (val>>uint(i))&1 == 1 {
			bw.data[byteIdx] |= 1 << bitIdx
		}
		bw.bitPos++
	}
}

func buildMgmtFrame(subtype uint8, order bool, payload []byte, addFCS bool) []byte {
	fc := uint16(TypeMgmt)<<2 | uint16(subtype)<<4
	if order {
		fc |= 1 << 15
	}
	hdrLen := 24
	if order {
		hdrLen += 4
	}
	raw := make([]byte, hdrLen+len(payload))
	binary.LittleEndian.PutUint16(raw[0:2], fc)
	copy(raw[4:10], []byte{0x3c, 0x6a, 0xd2, 0x0b, 0x62, 0xd5})  // RA
	copy(raw[10:16], []byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0x01}) // TA
	copy(raw[16:22], []byte{0x3c, 0x6a, 0xd2, 0x0b, 0x62, 0xd5}) // BSSID
	copy(raw[hdrLen:], payload)
	if addFCS {
		raw = append(raw, 0xde, 0xad, 0xbe, 0xef)
	}
	return raw
}

func almostEqual(a, b, eps float64) bool {
	return math.Abs(a-b) < eps
}

func TestParseVHTBFIRoundTrip(t *testing.T) {
	// VHT 2x2 SU, 20MHz, Ng=4 -> 14 subcarriers, codebook=0 -> bPhi=4, bPsi=2
	const (
		nc    = 2
		nr    = 2
		ns    = 14
		bPhi  = 4
		bPsi  = 2
		token = 42
	)
	var ctrl uint32
	ctrl |= (nc - 1) & 0x7
	ctrl |= ((nr - 1) & 0x7) << 3
	ctrl |= 0 << 6      // 20 MHz
	ctrl |= 2 << 8      // Ng = 4
	ctrl |= 0 << 10     // codebook 0
	ctrl |= 0 << 11     // SU
	ctrl |= 0 << 12     // remaining segments = 0
	ctrl |= 1 << 15     // first segment
	ctrl |= token << 18 // sounding dialog token

	var bw bitWriter
	wantPhi := make([]float64, ns)
	wantPsi := make([]float64, ns)
	for i := 0; i < ns; i++ {
		rawPhi := uint32(i % (1 << bPhi))
		rawPsi := uint32(i % (1 << bPsi))
		bw.writeLSB(rawPhi, bPhi)
		bw.writeLSB(rawPsi, bPsi)
		wantPhi[i] = dequantizePhi(rawPhi, bPhi)
		wantPsi[i] = dequantizePsi(rawPsi, bPsi)
	}

	payload := make([]byte, 0, 5+nc+len(bw.data))
	payload = append(payload, categoryVHT, actionVHTCompressedBF)
	payload = append(payload, byte(ctrl), byte(ctrl>>8), byte(ctrl>>16))
	// AvgSNR bytes: 0 -> 22.0 dB, 12 -> 25.0 dB
	payload = append(payload, 0, 12)
	payload = append(payload, bw.data...)

	raw := buildMgmtFrame(SubtypeActionNoAck, true, payload, true)
	frame, err := ParseFrame(raw, true)
	if err != nil {
		t.Fatalf("ParseFrame failed: %v", err)
	}
	if !frame.IsActionNoAck() || !frame.Order {
		t.Fatalf("unexpected frame flags: type=%d subtype=%d order=%v", frame.Type, frame.Subtype, frame.Order)
	}

	rep, ok, err := ParseBFI(frame)
	if err != nil || !ok {
		t.Fatalf("ParseBFI = (%v, %v), want ok", ok, err)
	}
	if rep.Standard != "VHT" || rep.Nc != 2 || rep.Nr != 2 || rep.BandwidthMHz != 20 || rep.Ng != 4 {
		t.Fatalf("unexpected header: %+v", rep)
	}
	if rep.SoundingToken != token || !rep.FirstSegment || rep.Subcarriers != ns {
		t.Fatalf("unexpected metadata: token=%d first=%v ns=%d", rep.SoundingToken, rep.FirstSegment, rep.Subcarriers)
	}
	if !almostEqual(rep.AvgSNR[0], 22.0, 1e-9) || !almostEqual(rep.AvgSNR[1], 25.0, 1e-9) {
		t.Fatalf("AvgSNR = %v, want [22 25]", rep.AvgSNR)
	}
	for i := 0; i < ns; i++ {
		if !almostEqual(rep.Phi[i], wantPhi[i], 1e-9) {
			t.Fatalf("Phi[%d] = %v, want %v", i, rep.Phi[i], wantPhi[i])
		}
		if !almostEqual(rep.Psi[i], wantPsi[i], 1e-9) {
			t.Fatalf("Psi[%d] = %v, want %v", i, rep.Psi[i], wantPsi[i])
		}
	}
}

func TestParseHEBFIRoundTrip(t *testing.T) {
	// HE 2x2 SU, 40MHz, Ng=16 -> 31 subcarriers, codebook=1 -> bPhi=6, bPsi=4
	const (
		nc    = 2
		nr    = 2
		ns    = 31
		bPhi  = 6
		bPsi  = 4
		token = 19
		ruS   = 2
		ruE   = 60
	)
	var ctrl uint64
	ctrl |= (nc - 1) & 0x7
	ctrl |= ((nr - 1) & 0x7) << 3
	ctrl |= 1 << 6  // 40 MHz
	ctrl |= 1 << 8  // Ng = 16
	ctrl |= 1 << 9  // codebook 1
	ctrl |= 0 << 10 // SU
	ctrl |= 1 << 15 // first segment
	ctrl |= ruS << 16
	ctrl |= ruE << 23
	ctrl |= token << 30

	var bw bitWriter
	wantPhi := make([]float64, ns)
	wantPsi := make([]float64, ns)
	for i := 0; i < ns; i++ {
		rawPhi := uint32((i * 3) % (1 << bPhi))
		rawPsi := uint32((i * 5) % (1 << bPsi))
		bw.writeLSB(rawPhi, bPhi)
		bw.writeLSB(rawPsi, bPsi)
		wantPhi[i] = dequantizePhi(rawPhi, bPhi)
		wantPsi[i] = dequantizePsi(rawPsi, bPsi)
	}

	payload := make([]byte, 0, 7+nc+len(bw.data))
	payload = append(payload, categoryHE, actionHECompressedBF)
	payload = append(payload, byte(ctrl), byte(ctrl>>8), byte(ctrl>>16), byte(ctrl>>24), byte(ctrl>>32))
	snr0 := int8(-8)
	payload = append(payload, byte(snr0), 4) // 20.0 dB, 23.0 dB
	payload = append(payload, bw.data...)

	raw := buildMgmtFrame(SubtypeActionNoAck, false, payload, false)
	frame, err := ParseFrame(raw, false)
	if err != nil {
		t.Fatalf("ParseFrame failed: %v", err)
	}
	rep, ok, err := ParseBFI(frame)
	if err != nil || !ok {
		t.Fatalf("ParseBFI = (%v, %v), want ok", ok, err)
	}
	if rep.Standard != "HE" || rep.BandwidthMHz != 40 || rep.Ng != 16 || rep.Codebook != 1 {
		t.Fatalf("unexpected HE metadata: %+v", rep)
	}
	if rep.RUStart != ruS || rep.RUEnd != ruE || rep.SoundingToken != token {
		t.Fatalf("RU/token = (%d, %d, %d), want (%d, %d, %d)", rep.RUStart, rep.RUEnd, rep.SoundingToken, ruS, ruE, token)
	}
	if rep.Subcarriers != ns {
		t.Fatalf("Subcarriers = %d, want %d", rep.Subcarriers, ns)
	}
	if !almostEqual(rep.AvgSNR[0], 20.0, 1e-9) || !almostEqual(rep.AvgSNR[1], 23.0, 1e-9) {
		t.Fatalf("AvgSNR = %v, want [20 23]", rep.AvgSNR)
	}
	for i := 0; i < ns; i++ {
		if !almostEqual(rep.Phi[i], wantPhi[i], 1e-9) || !almostEqual(rep.Psi[i], wantPsi[i], 1e-9) {
			t.Fatalf("sc %d mismatch: got (%v,%v) want (%v,%v)", i, rep.Phi[i], rep.Psi[i], wantPhi[i], wantPsi[i])
		}
	}
}

func TestParseHECQIOnlyAndTruncated(t *testing.T) {
	// HE CQI-only (FeedbackType = 2) returns metadata without angles.
	var ctrl uint64
	ctrl |= 1 << 3  // Nr=2
	ctrl |= 2 << 10 // CQI-only
	payload := []byte{categoryHE, actionHECompressedBF, byte(ctrl), byte(ctrl >> 8), byte(ctrl >> 16), byte(ctrl >> 24), byte(ctrl >> 32)}
	frame, err := ParseFrame(buildMgmtFrame(SubtypeActionNoAck, false, payload, false), false)
	if err != nil {
		t.Fatalf("ParseFrame failed: %v", err)
	}
	rep, ok, err := ParseBFI(frame)
	if err != nil || !ok {
		t.Fatalf("ParseBFI CQI = (%v, %v), want ok", ok, err)
	}
	if rep.FeedbackType != feedbackCQI || len(rep.Phi) != 0 || len(rep.Psi) != 0 {
		t.Fatalf("expected CQI-only with no angles, got %+v", rep)
	}

	// Truncated VHT payload returns no panic and 0 angles.
	truncPayload := []byte{categoryVHT, actionVHTCompressedBF, 0x09, 0x80, 0x00}
	frame2, err := ParseFrame(buildMgmtFrame(SubtypeAction, false, truncPayload, false), false)
	if err != nil {
		t.Fatalf("ParseFrame failed: %v", err)
	}
	rep2, ok, err := ParseBFI(frame2)
	if err != nil || !ok {
		t.Fatalf("ParseBFI trunc = (%v, %v), want ok", ok, err)
	}
	if len(rep2.Phi) != 0 || len(rep2.Psi) != 0 {
		t.Fatalf("expected 0 angles on truncated report, got %d/%d", len(rep2.Phi), len(rep2.Psi))
	}
}
