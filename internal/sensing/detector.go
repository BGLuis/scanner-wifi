package sensing

import (
	"fmt"
	"math"
	"sort"
	"time"

	"scanner-wifi/internal/dot11"
)

const (
	ModeAuto = "auto"
	ModeBFI  = "bfi"
	ModeRSSI = "rssi"

	StateCalibrating = "CALIBRATING"
	StateIdle        = "IDLE"
	StatePresence    = "PRESENCE"
	StateMotion      = "MOTION"
)

type Config struct {
	Mode              string
	CalibrateDuration time.Duration
	WindowDuration    time.Duration
	PresenceWindow    time.Duration
	BucketDuration    time.Duration
	HampelWindow      int
	HampelK           float64
	SensitivityK      float64
	HysteresisRatio   float64
	MinBFIFloor       float64
	MinRSSIFloor      float64
	MinPresenceFloor  float64
	MaxBFIGap         time.Duration
	MinBFISamples     int
}

func DefaultConfig() Config {
	return Config{
		Mode:              ModeAuto,
		CalibrateDuration: 10 * time.Second,
		WindowDuration:    1 * time.Second,
		PresenceWindow:    500 * time.Millisecond,
		BucketDuration:    100 * time.Millisecond,
		HampelWindow:      5,
		HampelK:           4.5,
		SensitivityK:      3.5,
		HysteresisRatio:   0.70,
		MinBFIFloor:       0.04,
		MinRSSIFloor:      0.35,
		MinPresenceFloor:  1.5,
		MaxBFIGap:         1500 * time.Millisecond,
		MinBFISamples:     2,
	}
}

type Snapshot struct {
	Timestamp         time.Time `json:"timestamp"`
	State             string    `json:"state"`
	ActiveMode        string    `json:"active_mode"`
	Score             float64   `json:"score"`
	Threshold         float64   `json:"threshold"`
	Baseline          float64   `json:"baseline"`
	PresenceScore     float64   `json:"presence_score"`
	PresenceThreshold float64   `json:"presence_threshold"`
	BFIScore          float64   `json:"bfi_score,omitempty"`
	BFIThreshold      float64   `json:"bfi_threshold,omitempty"`
	BFIRate           float64   `json:"bfi_rate_hz"`
	RSSIRate          float64   `json:"rssi_rate_hz"`
	SignalDBm         float64   `json:"signal_dbm"`
	BaseSignal        float64   `json:"base_signal_dbm,omitempty"`
	Chain0            float64   `json:"chain0_dbm,omitempty"`
	Chain1            float64   `json:"chain1_dbm,omitempty"`
	ChainDelta        float64   `json:"chain_delta_db,omitempty"`
	BaseDelta         float64   `json:"base_delta_db,omitempty"`
	HasChains         bool      `json:"has_chains"`
}

type linkKey struct {
	ta     dot11.MAC
	ra     dot11.MAC
	nr     int
	nc     int
	phiLen int
	psiLen int
}

type angleState struct {
	t   time.Time
	phi []float64
	psi []float64
}

type timedValue struct {
	t time.Time
	v float64
}

type rssiBucket struct {
	idx       int64
	t         time.Time
	sigSum    float64
	sigCount  int
	c0Sum     float64
	c1Sum     float64
	chainCnt  int
	deltaSum  float64
	pktCount  int
}

func (b *rssiBucket) meanSig() float64 {
	if b.sigCount == 0 {
		return 0
	}
	return b.sigSum / float64(b.sigCount)
}

func (b *rssiBucket) meanChains() (c0, c1, delta float64, ok bool) {
	if b.chainCnt == 0 {
		return 0, 0, 0, false
	}
	inv := 1.0 / float64(b.chainCnt)
	return b.c0Sum * inv, b.c1Sum * inv, b.deltaSum * inv, true
}

type Detector struct {
	cfg       Config
	startedAt time.Time
	state     string

	lastAngles map[linkKey]angleState
	bfiScores  []timedValue
	buckets    []rssiBucket

	bfiCalib          []float64
	rssiCalib         []float64
	sigCalib          []float64
	deltaCalib        []float64
	lastCalibBucket   int64
	hasCalibBucket    bool
	calibrated        bool
	bfiCalibrated     bool
	bfiBase           float64
	bfiThreshold      float64
	rssiBase          float64
	rssiThreshold     float64
	baseSig           float64
	baseDelta         float64
	hasBaseDelta      bool
	presenceThreshold float64
}

func NewDetector(cfg Config, now time.Time) *Detector {
	def := DefaultConfig()
	if cfg.Mode == "" {
		cfg.Mode = def.Mode
	}
	if cfg.CalibrateDuration <= 0 {
		cfg.CalibrateDuration = def.CalibrateDuration
	}
	if cfg.WindowDuration <= 0 {
		cfg.WindowDuration = def.WindowDuration
	}
	if cfg.PresenceWindow <= 0 {
		cfg.PresenceWindow = def.PresenceWindow
	}
	if cfg.BucketDuration <= 0 {
		cfg.BucketDuration = def.BucketDuration
	}
	if cfg.HampelWindow <= 0 {
		cfg.HampelWindow = def.HampelWindow
	}
	if cfg.HampelK <= 0 {
		cfg.HampelK = def.HampelK
	}
	if cfg.SensitivityK <= 0 {
		cfg.SensitivityK = def.SensitivityK
	}
	if cfg.HysteresisRatio <= 0 || cfg.HysteresisRatio >= 1 {
		cfg.HysteresisRatio = def.HysteresisRatio
	}
	if cfg.MinBFIFloor <= 0 {
		cfg.MinBFIFloor = def.MinBFIFloor
	}
	if cfg.MinRSSIFloor <= 0 {
		cfg.MinRSSIFloor = def.MinRSSIFloor
	}
	if cfg.MinPresenceFloor <= 0 {
		cfg.MinPresenceFloor = def.MinPresenceFloor
	}
	if cfg.MaxBFIGap <= 0 {
		cfg.MaxBFIGap = def.MaxBFIGap
	}
	if cfg.MinBFISamples <= 0 {
		cfg.MinBFISamples = def.MinBFISamples
	}
	return &Detector{
		cfg:        cfg,
		startedAt:  now,
		state:      StateCalibrating,
		lastAngles: make(map[linkKey]angleState),
	}
}

// CircularAngleDistance computes the shortest distance between two angles on [0, 2*pi).
func CircularAngleDistance(a, b float64) float64 {
	d := a - b
	return math.Abs(math.Atan2(math.Sin(d), math.Cos(d)))
}

func (d *Detector) AddBFI(now time.Time, rep *dot11.BFIReport) {
	if rep == nil || (len(rep.Phi) == 0 && len(rep.Psi) == 0) {
		return
	}
	key := linkKey{
		ta:     rep.TA,
		ra:     rep.RA,
		nr:     rep.Nr,
		nc:     rep.Nc,
		phiLen: len(rep.Phi),
		psiLen: len(rep.Psi),
	}
	prev, exists := d.lastAngles[key]
	if exists && now.Sub(prev.t) <= d.cfg.MaxBFIGap {
		var sumSq float64
		n := len(rep.Phi) + len(rep.Psi)
		for i := range rep.Phi {
			diff := CircularAngleDistance(rep.Phi[i], prev.phi[i])
			sumSq += diff * diff
		}
		for i := range rep.Psi {
			diff := CircularAngleDistance(rep.Psi[i], prev.psi[i])
			sumSq += diff * diff
		}
		if n > 0 {
			rms := math.Sqrt(sumSq / float64(n))
			d.bfiScores = append(d.bfiScores, timedValue{t: now, v: rms})
			if !d.calibrated && d.inCalibrationSamplePeriod(now) {
				if score, ok := d.currentBFIScore(); ok {
					d.bfiCalib = append(d.bfiCalib, score)
				}
			}
		}
	}
	phiCopy := make([]float64, len(rep.Phi))
	copy(phiCopy, rep.Phi)
	psiCopy := make([]float64, len(rep.Psi))
	copy(psiCopy, rep.Psi)
	d.lastAngles[key] = angleState{t: now, phi: phiCopy, psi: psiCopy}
	d.prune(now)
	if !d.calibrated && now.Sub(d.startedAt) >= d.cfg.CalibrateDuration {
		d.finalizeCalibration()
	}
}

func (d *Detector) AddRSSI(now time.Time, signalDBm int8, chainSignals []int8) {
	bDur := d.cfg.BucketDuration.Nanoseconds()
	bIdx := now.UnixNano() / bDur
	if now.UnixNano() < 0 && now.UnixNano()%bDur != 0 {
		bIdx--
	}

	var b *rssiBucket
	if n := len(d.buckets); n > 0 && d.buckets[n-1].idx == bIdx {
		b = &d.buckets[n-1]
	} else {
		// Record the just-closed bucket once during calibration so bursty A-MPDU
		// traffic cannot bias baseline statistics over quiet periods.
		if !d.calibrated && n > 0 && d.inCalibrationSamplePeriod(now) {
			d.sampleCalibrationBucket(d.buckets[n-1].idx)
		}
		d.buckets = append(d.buckets, rssiBucket{idx: bIdx, t: now})
		b = &d.buckets[len(d.buckets)-1]
	}

	b.t = now
	b.sigSum += float64(signalDBm)
	b.sigCount++
	b.pktCount++
	if len(chainSignals) >= 2 {
		c0 := float64(chainSignals[0])
		c1 := float64(chainSignals[1])
		b.c0Sum += c0
		b.c1Sum += c1
		b.deltaSum += c0 - c1
		b.chainCnt++
	}

	d.prune(now)
	if !d.calibrated && now.Sub(d.startedAt) >= d.cfg.CalibrateDuration {
		d.finalizeCalibration()
	}
}

func (d *Detector) inCalibrationSamplePeriod(now time.Time) bool {
	elapsed := now.Sub(d.startedAt)
	if elapsed >= d.cfg.CalibrateDuration {
		return false
	}
	if d.cfg.CalibrateDuration >= 4*time.Second && elapsed < 1*time.Second {
		return false
	}
	return true
}

func (d *Detector) sampleCalibrationBucket(bucketIdx int64) {
	if d.hasCalibBucket && bucketIdx == d.lastCalibBucket {
		return
	}
	stats := d.computeRSSIStats()
	if !stats.ready {
		return
	}
	d.hasCalibBucket = true
	d.lastCalibBucket = bucketIdx
	d.rssiCalib = append(d.rssiCalib, stats.motionScore)
	d.sigCalib = append(d.sigCalib, stats.sigMed)
	if stats.hasChains {
		d.deltaCalib = append(d.deltaCalib, stats.deltaMed)
	}
}

func (d *Detector) prune(now time.Time) {
	cutoff := now.Add(-d.cfg.WindowDuration)
	idx := 0
	for idx < len(d.bfiScores) && d.bfiScores[idx].t.Before(cutoff) {
		idx++
	}
	if idx > 0 {
		d.bfiScores = append([]timedValue(nil), d.bfiScores[idx:]...)
	}
	idx = 0
	for idx < len(d.buckets) && d.buckets[idx].t.Before(cutoff) {
		idx++
	}
	if idx > 0 {
		d.buckets = append([]rssiBucket(nil), d.buckets[idx:]...)
	}
}

func (d *Detector) finalizeCalibration() {
	if len(d.buckets) > 0 {
		d.sampleCalibrationBucket(d.buckets[len(d.buckets)-1].idx)
	}
	d.calibrated = true
	d.bfiCalibrated = len(d.bfiCalib) > 0
	d.state = StateIdle
	d.bfiBase, d.bfiThreshold = calcThreshold(d.bfiCalib, d.cfg.SensitivityK, d.cfg.MinBFIFloor)
	d.rssiBase, d.rssiThreshold = calcThreshold(d.rssiCalib, d.cfg.SensitivityK, d.cfg.MinRSSIFloor)

	var sigMAD, deltaMAD float64
	d.baseSig, sigMAD = medianAndMAD(d.sigCalib)
	if len(d.deltaCalib) > 0 {
		d.hasBaseDelta = true
		d.baseDelta, deltaMAD = medianAndMAD(d.deltaCalib)
		spread := deltaMAD*1.4826 + 0.5*(sigMAD*1.4826)
		d.presenceThreshold = d.cfg.SensitivityK * spread
	} else {
		d.hasBaseDelta = false
		d.presenceThreshold = d.cfg.SensitivityK * (sigMAD * 1.4826)
	}
	if d.presenceThreshold < d.cfg.MinPresenceFloor {
		d.presenceThreshold = d.cfg.MinPresenceFloor
	}
}

func calcThreshold(samples []float64, k, floor float64) (base, thresh float64) {
	if len(samples) == 0 {
		return 0, k * floor
	}
	base, mad := medianAndMAD(samples)
	spread := mad * 1.4826
	if spread < floor {
		spread = floor
	}
	return base, base + k*spread
}

func (d *Detector) currentBFIScore() (float64, bool) {
	if len(d.bfiScores) == 0 {
		return 0, false
	}
	vals := make([]float64, len(d.bfiScores))
	for i, s := range d.bfiScores {
		vals[i] = s.v
	}
	med, _ := medianAndMAD(vals)
	return med, true
}

type rssiStats struct {
	ready       bool
	hasChains   bool
	pktTotal    int
	motionScore float64
	sigMed      float64
	c0Med       float64
	c1Med       float64
	deltaMed    float64
}

func (d *Detector) computeRSSIStats() rssiStats {
	var st rssiStats
	if len(d.buckets) == 0 {
		return st
	}
	sigs := make([]float64, 0, len(d.buckets))
	c0s := make([]float64, 0, len(d.buckets))
	c1s := make([]float64, 0, len(d.buckets))
	deltas := make([]float64, 0, len(d.buckets))

	for i := range d.buckets {
		b := &d.buckets[i]
		st.pktTotal += b.pktCount
		if b.sigCount > 0 {
			sigs = append(sigs, b.meanSig())
		}
		if c0, c1, delta, ok := b.meanChains(); ok {
			c0s = append(c0s, c0)
			c1s = append(c1s, c1)
			deltas = append(deltas, delta)
		}
	}

	if len(sigs) > 0 {
		cleanSig := hampelFilter(sigs, d.cfg.HampelWindow, d.cfg.HampelK, d.cfg.MinRSSIFloor)
		tailSig := d.presenceTail(cleanSig)
		st.sigMed, _ = medianAndMAD(tailSig)
		if len(deltas) > 0 {
			st.hasChains = true
			cleanC0 := hampelFilter(c0s, d.cfg.HampelWindow, d.cfg.HampelK, d.cfg.MinRSSIFloor)
			cleanC1 := hampelFilter(c1s, d.cfg.HampelWindow, d.cfg.HampelK, d.cfg.MinRSSIFloor)
			cleanDelta := hampelFilter(deltas, d.cfg.HampelWindow, d.cfg.HampelK, d.cfg.MinRSSIFloor)
			st.c0Med, _ = medianAndMAD(d.presenceTail(cleanC0))
			st.c1Med, _ = medianAndMAD(d.presenceTail(cleanC1))
			st.deltaMed, _ = medianAndMAD(d.presenceTail(cleanDelta))
			if len(cleanDelta) >= 3 && len(cleanSig) >= 3 {
				st.ready = true
				st.motionScore = stddev(cleanDelta) + 0.5*stddev(cleanSig)
			}
		} else if len(cleanSig) >= 3 {
			st.ready = true
			st.motionScore = stddev(cleanSig)
		}
	}

	return st
}

func (d *Detector) presenceTail(vals []float64) []float64 {
	if len(vals) == 0 {
		return vals
	}
	count := int(d.cfg.PresenceWindow / d.cfg.BucketDuration)
	if count < 1 {
		count = 1
	}
	if count >= len(vals) {
		return vals
	}
	return vals[len(vals)-count:]
}

// hampelFilter replaces isolated impulse outliers with the local window median.
// minScale prevents MAD=0 on quantized constant windows from letting spikes through.
func hampelFilter(vals []float64, win int, k, minScale float64) []float64 {
	n := len(vals)
	if n < 3 || win < 3 {
		cp := make([]float64, n)
		copy(cp, vals)
		return cp
	}
	half := win / 2
	out := make([]float64, n)
	for i := 0; i < n; i++ {
		lo := i - half
		if lo < 0 {
			lo = 0
		}
		hi := i + half + 1
		if hi > n {
			hi = n
		}
		med, mad := medianAndMAD(vals[lo:hi])
		scale := mad * 1.4826
		if scale < minScale {
			scale = minScale
		}
		if scale > 0 && math.Abs(vals[i]-med) > k*scale {
			out[i] = med
		} else {
			out[i] = vals[i]
		}
	}
	return out
}

func stddev(vals []float64) float64 {
	n := len(vals)
	if n < 2 {
		return 0
	}
	var sum float64
	for _, v := range vals {
		sum += v
	}
	mean := sum / float64(n)
	var sq float64
	for _, v := range vals {
		diff := v - mean
		sq += diff * diff
	}
	return math.Sqrt(sq / float64(n))
}

func medianAndMAD(vals []float64) (med, mad float64) {
	if len(vals) == 0 {
		return 0, 0
	}
	cp := make([]float64, len(vals))
	copy(cp, vals)
	sort.Float64s(cp)
	med = sortedMedian(cp)

	devs := make([]float64, len(cp))
	for i, v := range cp {
		devs[i] = math.Abs(v - med)
	}
	sort.Float64s(devs)
	mad = sortedMedian(devs)
	return med, mad
}

func sortedMedian(sorted []float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	mid := n / 2
	if n%2 == 1 {
		return sorted[mid]
	}
	return 0.5 * (sorted[mid-1] + sorted[mid])
}

func (d *Detector) Evaluate(now time.Time) Snapshot {
	d.prune(now)
	if !d.calibrated && now.Sub(d.startedAt) >= d.cfg.CalibrateDuration {
		d.finalizeCalibration()
	}

	winSec := d.cfg.WindowDuration.Seconds()
	bfiRate := float64(len(d.bfiScores)) / winSec
	bfiScore, _ := d.currentBFIScore()
	bfiHasWindow := len(d.bfiScores) >= d.cfg.MinBFISamples
	bfiAutoReady := bfiHasWindow && d.bfiCalibrated
	rs := d.computeRSSIStats()
	rssiRate := float64(rs.pktTotal) / winSec

	var presenceScore float64
	presenceApplicable := false
	if d.calibrated && d.cfg.Mode != ModeBFI && len(d.buckets) > 0 {
		presenceApplicable = true
		if d.hasBaseDelta && rs.hasChains {
			presenceScore = math.Abs(rs.deltaMed-d.baseDelta) + 0.5*math.Abs(rs.sigMed-d.baseSig)
		} else {
			presenceScore = math.Abs(rs.sigMed - d.baseSig)
		}
	}

	var (
		active      string
		score       float64
		thresh      float64
		base        float64
		motionEnter bool
		motionStay  bool
	)

	hyst := d.cfg.HysteresisRatio
	switch d.cfg.Mode {
	case ModeBFI:
		active = ModeBFI
		score = bfiScore
		thresh = d.bfiThreshold
		base = d.bfiBase
		motionEnter = bfiHasWindow && bfiScore > d.bfiThreshold
		motionStay = bfiHasWindow && bfiScore > d.bfiThreshold*hyst
	case ModeRSSI:
		active = ModeRSSI
		score = rs.motionScore
		thresh = d.rssiThreshold
		base = d.rssiBase
		motionEnter = rs.ready && rs.motionScore > d.rssiThreshold
		motionStay = rs.ready && rs.motionScore > d.rssiThreshold*hyst
	case ModeAuto:
		switch {
		case bfiAutoReady && rs.ready:
			active = "bfi+rssi"
			bfiRatio := bfiScore / d.bfiThreshold
			rssiRatio := rs.motionScore / d.rssiThreshold
			if bfiRatio >= rssiRatio {
				score, thresh, base = bfiScore, d.bfiThreshold, d.bfiBase
			} else {
				score, thresh, base = rs.motionScore, d.rssiThreshold, d.rssiBase
			}
			motionEnter = (bfiScore > d.bfiThreshold) || (rs.motionScore > d.rssiThreshold)
			motionStay = (bfiScore > d.bfiThreshold*hyst) || (rs.motionScore > d.rssiThreshold*hyst)
		case bfiAutoReady:
			active = ModeBFI
			score, thresh, base = bfiScore, d.bfiThreshold, d.bfiBase
			motionEnter = bfiScore > d.bfiThreshold
			motionStay = bfiScore > d.bfiThreshold*hyst
		default:
			active = ModeRSSI
			score, thresh, base = rs.motionScore, d.rssiThreshold, d.rssiBase
			motionEnter = rs.ready && rs.motionScore > d.rssiThreshold
			motionStay = rs.ready && rs.motionScore > d.rssiThreshold*hyst
		}
	default:
		panic(fmt.Sprintf("unknown sensing mode: %s", d.cfg.Mode))
	}

	presenceEnter := presenceApplicable && presenceScore > d.presenceThreshold
	presenceStay := presenceApplicable && presenceScore > d.presenceThreshold*hyst

	if !d.calibrated {
		d.state = StateCalibrating
	} else {
		switch d.state {
		case StateMotion:
			switch {
			case motionStay:
				d.state = StateMotion
			case presenceEnter:
				d.state = StatePresence
			default:
				d.state = StateIdle
			}
		case StatePresence:
			switch {
			case motionEnter:
				d.state = StateMotion
			case presenceStay:
				d.state = StatePresence
			default:
				d.state = StateIdle
			}
		default: // IDLE
			switch {
			case motionEnter:
				d.state = StateMotion
			case presenceEnter:
				d.state = StatePresence
			default:
				d.state = StateIdle
			}
		}
	}

	return Snapshot{
		Timestamp:         now,
		State:             d.state,
		ActiveMode:        active,
		Score:             score,
		Threshold:         thresh,
		Baseline:          base,
		PresenceScore:     presenceScore,
		PresenceThreshold: d.presenceThreshold,
		BFIScore:          bfiScore,
		BFIThreshold:      d.bfiThreshold,
		BFIRate:           bfiRate,
		RSSIRate:          rssiRate,
		SignalDBm:         rs.sigMed,
		BaseSignal:        d.baseSig,
		Chain0:            rs.c0Med,
		Chain1:            rs.c1Med,
		ChainDelta:        rs.deltaMed,
		BaseDelta:         d.baseDelta,
		HasChains:         rs.hasChains,
	}
}
