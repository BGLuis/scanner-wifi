package sensing

import (
	"math"
	"testing"
	"time"

	"scanner-wifi/internal/dot11"
)

func TestCircularAngleDistanceWrapAround(t *testing.T) {
	a := 0.01
	b := 2*math.Pi - 0.01
	got := CircularAngleDistance(a, b)
	if math.Abs(got-0.02) > 1e-9 {
		t.Fatalf("CircularAngleDistance(%v, %v) = %v, want 0.02", a, b, got)
	}
}

func makeTestBFI(offset float64) *dot11.BFIReport {
	return &dot11.BFIReport{
		Standard: "HE",
		TA:       dot11.MAC{1, 2, 3, 4, 5, 6},
		RA:       dot11.MAC{6, 5, 4, 3, 2, 1},
		Nr:       2,
		Nc:       2,
		Phi:      []float64{0.5 + offset, 1.0 - offset, 1.5 + offset, 2.0 - offset},
		Psi:      []float64{0.2 + offset, 0.4 + offset, 0.6 - offset, 0.8 + offset},
	}
}

func TestDetectorBFIMotionAndRecovery(t *testing.T) {
	t0 := time.Unix(1000, 0)
	det := NewDetector(Config{
		Mode:              ModeAuto,
		CalibrateDuration: 2 * time.Second,
		WindowDuration:    1 * time.Second,
		SensitivityK:      3.5,
		MinBFIFloor:       0.04,
	}, t0)

	for i := 0; i < 20; i++ {
		now := t0.Add(time.Duration(i*100) * time.Millisecond)
		det.AddBFI(now, makeTestBFI(0.005*float64(i%2)))
	}
	snap := det.Evaluate(t0.Add(2100 * time.Millisecond))
	if snap.ActiveMode != ModeBFI {
		t.Fatalf("ActiveMode = %s, want %s", snap.ActiveMode, ModeBFI)
	}
	if snap.State != StateIdle {
		t.Fatalf("post-calib State = %s (score=%.4f thresh=%.4f), want IDLE", snap.State, snap.Score, snap.Threshold)
	}

	for i := 0; i < 12; i++ {
		now := t0.Add(time.Duration(2200+i*100) * time.Millisecond)
		det.AddBFI(now, makeTestBFI(0.45*float64(i%2)))
	}
	snap = det.Evaluate(t0.Add(3400 * time.Millisecond))
	if snap.State != StateMotion {
		t.Fatalf("motion State = %s (score=%.4f thresh=%.4f), want MOTION", snap.State, snap.Score, snap.Threshold)
	}

	for i := 0; i < 12; i++ {
		now := t0.Add(time.Duration(3500+i*100) * time.Millisecond)
		det.AddBFI(now, makeTestBFI(0.002*float64(i%2)))
	}
	snap = det.Evaluate(t0.Add(4700 * time.Millisecond))
	if snap.State != StateIdle {
		t.Fatalf("recovery State = %s (score=%.4f thresh=%.4f), want IDLE", snap.State, snap.Score, snap.Threshold)
	}
}

func TestDetectorRSSIFallbackWithChains(t *testing.T) {
	t0 := time.Unix(2000, 0)
	det := NewDetector(Config{
		Mode:              ModeAuto,
		CalibrateDuration: 2 * time.Second,
		WindowDuration:    1 * time.Second,
		SensitivityK:      3.5,
		MinRSSIFloor:      0.35,
	}, t0)

	for i := 0; i < 20; i++ {
		now := t0.Add(time.Duration(i*100) * time.Millisecond)
		det.AddRSSI(now, -50, []int8{-50, -52})
	}
	snap := det.Evaluate(t0.Add(2100 * time.Millisecond))
	if snap.ActiveMode != ModeRSSI {
		t.Fatalf("ActiveMode = %s, want %s", snap.ActiveMode, ModeRSSI)
	}
	if snap.State != StateIdle {
		t.Fatalf("post-calib RSSI State = %s (score=%.4f thresh=%.4f), want IDLE", snap.State, snap.Score, snap.Threshold)
	}
	if !snap.HasChains || snap.SignalDBm != -50 || snap.Chain0 != -50 || snap.Chain1 != -52 || snap.ChainDelta != 2 {
		t.Fatalf("unexpected RSSI telemetry: sig=%.1f hasChains=%v c0=%.1f c1=%.1f delta=%.1f",
			snap.SignalDBm, snap.HasChains, snap.Chain0, snap.Chain1, snap.ChainDelta)
	}

	for i := 0; i < 12; i++ {
		now := t0.Add(time.Duration(2200+i*100) * time.Millisecond)
		if i%2 == 0 {
			det.AddRSSI(now, -46, []int8{-44, -55})
		} else {
			det.AddRSSI(now, -56, []int8{-58, -48})
		}
	}
	snap = det.Evaluate(t0.Add(3400 * time.Millisecond))
	if snap.State != StateMotion {
		t.Fatalf("RSSI motion State = %s (score=%.4f thresh=%.4f), want MOTION", snap.State, snap.Score, snap.Threshold)
	}
}

func TestHampelFilterRemovesIsolatedSpike(t *testing.T) {
	in := []float64{-42, -42.1, -41.9, -22, -42.0, -42.1, -41.9, -42.0}
	out := hampelFilter(in, 5, 4.5, 0.35)
	if math.Abs(out[3]-(-42.0)) > 0.2 {
		t.Fatalf("spike not suppressed: out[3] = %v, want ~-42.0", out[3])
	}

	// End-to-end: a single +20 dB impulse on a stable room must stay IDLE.
	t0 := time.Unix(3000, 0)
	det := NewDetector(Config{
		Mode:              ModeRSSI,
		CalibrateDuration: 2 * time.Second,
		WindowDuration:    1 * time.Second,
		SensitivityK:      3.5,
		MinRSSIFloor:      0.35,
	}, t0)
	for i := 0; i < 20; i++ {
		now := t0.Add(time.Duration(i*100) * time.Millisecond)
		det.AddRSSI(now, -42, []int8{-43, -42})
	}
	_ = det.Evaluate(t0.Add(2100 * time.Millisecond))

	for i := 0; i < 10; i++ {
		now := t0.Add(time.Duration(2200+i*100) * time.Millisecond)
		if i == 5 {
			det.AddRSSI(now, -22, []int8{-20, -42})
		} else {
			det.AddRSSI(now, -42, []int8{-43, -42})
		}
	}
	snap := det.Evaluate(t0.Add(3150 * time.Millisecond))
	if snap.State != StateIdle {
		t.Fatalf("isolated spike triggered %s (score=%.4f thresh=%.4f), want IDLE", snap.State, snap.Score, snap.Threshold)
	}
}

func TestDetectorStaticPresenceAndClear(t *testing.T) {
	t0 := time.Unix(4000, 0)
	det := NewDetector(Config{
		Mode:              ModeRSSI,
		CalibrateDuration: 2 * time.Second,
		WindowDuration:    1 * time.Second,
		SensitivityK:      3.5,
		MinRSSIFloor:      0.35,
		MinPresenceFloor:  1.5,
	}, t0)

	// Empty room baseline: delta = -1 dB
	for i := 0; i < 20; i++ {
		now := t0.Add(time.Duration(i*100) * time.Millisecond)
		det.AddRSSI(now, -41, []int8{-42, -41})
	}
	snap := det.Evaluate(t0.Add(2100 * time.Millisecond))
	if snap.State != StateIdle {
		t.Fatalf("post-calib State = %s, want IDLE", snap.State)
	}

	// Person stands still: static shift delta = -6 dB, low internal variance
	for i := 0; i < 15; i++ {
		now := t0.Add(time.Duration(2200+i*100) * time.Millisecond)
		det.AddRSSI(now, -41, []int8{-47, -41})
	}
	snap = det.Evaluate(t0.Add(3700 * time.Millisecond))
	if snap.State != StatePresence {
		t.Fatalf("static shift State = %s (pres=%.2f/%.2f score=%.2f/%.2f), want PRESENCE",
			snap.State, snap.PresenceScore, snap.PresenceThreshold, snap.Score, snap.Threshold)
	}

	// Person leaves: return to delta = -1 dB
	for i := 0; i < 15; i++ {
		now := t0.Add(time.Duration(3800+i*100) * time.Millisecond)
		det.AddRSSI(now, -41, []int8{-42, -41})
	}
	snap = det.Evaluate(t0.Add(5300 * time.Millisecond))
	if snap.State != StateIdle {
		t.Fatalf("after leave State = %s (pres=%.2f/%.2f), want IDLE",
			snap.State, snap.PresenceScore, snap.PresenceThreshold)
	}
}

func TestDetectorHysteresisPreventsChattering(t *testing.T) {
	t0 := time.Unix(5000, 0)
	det := NewDetector(Config{
		Mode:              ModeBFI,
		CalibrateDuration: 2 * time.Second,
		WindowDuration:    1 * time.Second,
		SensitivityK:      3.5,
		HysteresisRatio:   0.70,
		MinBFIFloor:       0.10, // thresh = 0 + 3.5 * 0.10 = 0.35; stay > 0.245
	}, t0)

	for i := 0; i < 20; i++ {
		now := t0.Add(time.Duration(i*100) * time.Millisecond)
		det.AddBFI(now, makeTestBFI(0))
	}
	snap := det.Evaluate(t0.Add(2100 * time.Millisecond))
	if snap.State != StateIdle {
		t.Fatalf("post-calib State = %s, want IDLE", snap.State)
	}

	// Cross above 1.0 * threshold (0.35) -> MOTION
	for i := 0; i < 10; i++ {
		now := t0.Add(time.Duration(2200+i*100) * time.Millisecond)
		det.AddBFI(now, makeTestBFI(0.5*float64(i%2)))
	}
	snap = det.Evaluate(t0.Add(3150 * time.Millisecond))
	if snap.State != StateMotion {
		t.Fatalf("above thresh State = %s (score=%.3f thresh=%.3f), want MOTION", snap.State, snap.Score, snap.Threshold)
	}

	// Drop to ~0.29 (between 0.70*0.35=0.245 and 0.35) -> must stay MOTION
	for i := 0; i < 10; i++ {
		now := t0.Add(time.Duration(3200+i*100) * time.Millisecond)
		det.AddBFI(now, makeTestBFI(0.29*float64(i%2)))
	}
	snap = det.Evaluate(t0.Add(4150 * time.Millisecond))
	if snap.State != StateMotion {
		t.Fatalf("hysteresis band State = %s (score=%.3f thresh=%.3f), want MOTION", snap.State, snap.Score, snap.Threshold)
	}

	// Drop below 0.245 -> IDLE
	for i := 0; i < 10; i++ {
		now := t0.Add(time.Duration(4200+i*100) * time.Millisecond)
		det.AddBFI(now, makeTestBFI(0.05*float64(i%2)))
	}
	snap = det.Evaluate(t0.Add(5150 * time.Millisecond))
	if snap.State != StateIdle {
		t.Fatalf("below hysteresis State = %s (score=%.3f thresh=%.3f), want IDLE", snap.State, snap.Score, snap.Threshold)
	}
}

func TestDetectorAutoFusionBFIRSSI(t *testing.T) {
	t0 := time.Unix(6000, 0)
	det := NewDetector(Config{
		Mode:              ModeAuto,
		CalibrateDuration: 2 * time.Second,
		WindowDuration:    1 * time.Second,
		SensitivityK:      3.5,
		MinBFIFloor:       0.04,
		MinRSSIFloor:      0.35,
	}, t0)

	for i := 0; i < 20; i++ {
		now := t0.Add(time.Duration(i*100) * time.Millisecond)
		det.AddBFI(now, makeTestBFI(0))
		det.AddRSSI(now, -42, []int8{-42, -41})
	}
	snap := det.Evaluate(t0.Add(2100 * time.Millisecond))
	if snap.ActiveMode != "bfi+rssi" || snap.State != StateIdle {
		t.Fatalf("post-calib = (mode=%s, state=%s), want (bfi+rssi, IDLE)", snap.ActiveMode, snap.State)
	}

	// Case 1: calm RSSI + disturbed BFI -> MOTION via bfi+rssi
	for i := 0; i < 12; i++ {
		now := t0.Add(time.Duration(2200+i*100) * time.Millisecond)
		det.AddRSSI(now, -42, []int8{-42, -41})
		det.AddBFI(now, makeTestBFI(0.45*float64(i%2)))
	}
	snap = det.Evaluate(t0.Add(3400 * time.Millisecond))
	if snap.ActiveMode != "bfi+rssi" || snap.State != StateMotion {
		t.Fatalf("BFI-driven fusion = (mode=%s, state=%s, bfi=%.3f/%.3f), want (bfi+rssi, MOTION)",
			snap.ActiveMode, snap.State, snap.BFIScore, snap.BFIThreshold)
	}

	// Settle both
	for i := 0; i < 12; i++ {
		now := t0.Add(time.Duration(3500+i*100) * time.Millisecond)
		det.AddRSSI(now, -42, []int8{-42, -41})
		det.AddBFI(now, makeTestBFI(0))
	}
	_ = det.Evaluate(t0.Add(4700 * time.Millisecond))

	// Case 2: calm BFI + disturbed RSSI -> MOTION via bfi+rssi
	for i := 0; i < 12; i++ {
		now := t0.Add(time.Duration(4800+i*100) * time.Millisecond)
		det.AddBFI(now, makeTestBFI(0))
		if i%2 == 0 {
			det.AddRSSI(now, -38, []int8{-36, -46})
		} else {
			det.AddRSSI(now, -46, []int8{-48, -38})
		}
	}
	snap = det.Evaluate(t0.Add(6000 * time.Millisecond))
	if snap.ActiveMode != "bfi+rssi" || snap.State != StateMotion {
		t.Fatalf("RSSI-driven fusion = (mode=%s, state=%s, score=%.3f/%.3f), want (bfi+rssi, MOTION)",
			snap.ActiveMode, snap.State, snap.Score, snap.Threshold)
	}
}

func TestDetectorIgnoresSporadicUncalibratedBFI(t *testing.T) {
	// (a) Calibrated with RSSI only -> sporadic BFI frames must not trigger MOTION in auto mode.
	t0 := time.Unix(7000, 0)
	det := NewDetector(Config{
		Mode:              ModeAuto,
		CalibrateDuration: 2 * time.Second,
		WindowDuration:    2 * time.Second,
		MaxBFIGap:         1500 * time.Millisecond,
		MinBFISamples:     2,
		MinBFIFloor:       0.04,
		MinRSSIFloor:      0.35,
	}, t0)

	for i := 0; i < 20; i++ {
		now := t0.Add(time.Duration(i*100) * time.Millisecond)
		det.AddRSSI(now, -42, []int8{-42, -41})
	}
	snap := det.Evaluate(t0.Add(2100 * time.Millisecond))
	if snap.State != StateIdle || snap.ActiveMode != ModeRSSI {
		t.Fatalf("post-calib = (%s, %s), want (IDLE, rssi)", snap.State, snap.ActiveMode)
	}

	// Two wildly different BFI frames 200ms apart, plus calm RSSI: still uncalibrated BFI.
	det.AddRSSI(t0.Add(2200*time.Millisecond), -42, []int8{-42, -41})
	det.AddBFI(t0.Add(2200*time.Millisecond), makeTestBFI(0))
	det.AddRSSI(t0.Add(2400*time.Millisecond), -42, []int8{-42, -41})
	det.AddBFI(t0.Add(2400*time.Millisecond), makeTestBFI(1.2))
	det.AddRSSI(t0.Add(2600*time.Millisecond), -42, []int8{-42, -41})
	det.AddBFI(t0.Add(2600*time.Millisecond), makeTestBFI(0.1))

	snap = det.Evaluate(t0.Add(2700 * time.Millisecond))
	if snap.State != StateIdle || snap.ActiveMode != ModeRSSI {
		t.Fatalf("uncalibrated BFI triggered (%s, %s, bfi=%.3f/%.3f), want (IDLE, rssi)",
			snap.State, snap.ActiveMode, snap.BFIScore, snap.BFIThreshold)
	}

	// (b) Calibrated BFI with a gap > MaxBFIGap must not record a spurious angle diff.
	t1 := time.Unix(8000, 0)
	det2 := NewDetector(Config{
		Mode:              ModeBFI,
		CalibrateDuration: 2 * time.Second,
		WindowDuration:    2 * time.Second,
		MaxBFIGap:         1500 * time.Millisecond,
		MinBFISamples:     2,
		MinBFIFloor:       0.04,
	}, t1)
	for i := 0; i < 20; i++ {
		det2.AddBFI(t1.Add(time.Duration(i*100)*time.Millisecond), makeTestBFI(0))
	}
	_ = det2.Evaluate(t1.Add(2100 * time.Millisecond))

	// First frame after > 1.5s gap: previous angle expired, so no diff should be queued.
	det2.AddBFI(t1.Add(5000*time.Millisecond), makeTestBFI(1.5))
	snap2 := det2.Evaluate(t1.Add(5100 * time.Millisecond))
	if snap2.BFIRate != 0 || snap2.State != StateIdle {
		t.Fatalf("gap > MaxBFIGap produced rate=%.2f state=%s, want (0, IDLE)", snap2.BFIRate, snap2.State)
	}
}

func TestDetectorLowLatencyPresenceTransition(t *testing.T) {
	t0 := time.Unix(9000, 0)
	det := NewDetector(Config{
		Mode:              ModeRSSI,
		CalibrateDuration: 2 * time.Second,
		WindowDuration:    1 * time.Second,
		PresenceWindow:    500 * time.Millisecond,
		MinRSSIFloor:      0.35,
		MinPresenceFloor:  1.5,
	}, t0)

	// Empty room baseline: delta = -2 dB
	for i := 0; i < 20; i++ {
		det.AddRSSI(t0.Add(time.Duration(i*100)*time.Millisecond), -42, []int8{-44, -42})
	}
	snap := det.Evaluate(t0.Add(2050 * time.Millisecond))
	if snap.State != StateIdle {
		t.Fatalf("post-calib State = %s, want IDLE", snap.State)
	}

	// Only 500ms (5 buckets) at delta = -5 dB should already trip PRESENCE/MOTION.
	for i := 0; i < 5; i++ {
		det.AddRSSI(t0.Add(time.Duration(2100+i*100)*time.Millisecond), -42, []int8{-47, -42})
	}
	snap = det.Evaluate(t0.Add(2550 * time.Millisecond))
	if snap.State == StateIdle {
		t.Fatalf("500ms after shift State = IDLE (pres=%.2f/%.2f score=%.2f/%.2f), want PRESENCE or MOTION",
			snap.PresenceScore, snap.PresenceThreshold, snap.Score, snap.Threshold)
	}
}
