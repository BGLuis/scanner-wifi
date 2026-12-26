package dot11

import (
	"encoding/binary"
	"math"
)

const (
	categoryVHT = 21
	categoryHE  = 30

	actionVHTCompressedBF = 0
	actionHECompressedBF  = 0

	feedbackSU  = 0
	feedbackMU  = 1
	feedbackCQI = 2
)

type BFIReport struct {
	Standard          string // "VHT" or "HE"
	TA                MAC
	RA                MAC
	BSSID             MAC
	Nc                int
	Nr                int
	BWIndex           int
	BandwidthMHz      int
	Ng                int
	Codebook          int
	FeedbackType      int // 0=SU, 1=MU, 2=CQI (HE)
	RemainingSegments int
	FirstSegment      bool
	SoundingToken     uint8
	RUStart           uint8
	RUEnd             uint8
	Subcarriers       int
	AvgSNR            []float64
	Phi               []float64
	Psi               []float64
}

func bandwidthFromIndex(idx int) int {
	switch idx {
	case 0:
		return 20
	case 1:
		return 40
	case 2:
		return 80
	case 3:
		return 160
	default:
		return 0
	}
}

func angleBitWidths(feedbackType, codebook int) (bPhi, bPsi int, ok bool) {
	switch feedbackType {
	case feedbackSU:
		if codebook == 0 {
			return 4, 2, true
		}
		return 6, 4, true
	case feedbackMU:
		if codebook == 0 {
			return 7, 5, true
		}
		return 9, 7, true
	default:
		return 0, 0, false
	}
}

func expectedSubcarriers(standard string, bwMHz, ng int) int {
	if standard == "VHT" {
		switch bwMHz {
		case 20:
			switch ng {
			case 1:
				return 56
			case 2:
				return 28
			case 4:
				return 14
			}
		case 40:
			switch ng {
			case 1:
				return 114
			case 2:
				return 57
			case 4:
				return 29
			}
		case 80:
			switch ng {
			case 1:
				return 242
			case 2:
				return 121
			case 4:
				return 62
			}
		case 160:
			switch ng {
			case 1:
				return 484
			case 2:
				return 242
			case 4:
				return 122
			}
		}
	} else if standard == "HE" {
		switch bwMHz {
		case 20:
			if ng == 4 {
				return 61
			}
			if ng == 16 {
				return 16
			}
		case 40:
			if ng == 4 {
				return 122
			}
			if ng == 16 {
				return 31
			}
		case 80:
			if ng == 4 {
				return 250
			}
			if ng == 16 {
				return 63
			}
		case 160:
			if ng == 4 {
				return 500
			}
			if ng == 16 {
				return 125
			}
		}
	}
	return 0
}

type bitReader struct {
	data   []byte
	bitPos int
}

func (br *bitReader) remaining() int {
	return len(br.data)*8 - br.bitPos
}

// readLSB reads width bits in IEEE 802.11 LSB-first order across byte boundaries.
func (br *bitReader) readLSB(width int) (uint32, bool) {
	if width <= 0 || width > 32 || br.remaining() < width {
		return 0, false
	}
	var val uint32
	for i := 0; i < width; i++ {
		byteIdx := br.bitPos / 8
		bitIdx := uint(br.bitPos % 8)
		bit := (br.data[byteIdx] >> bitIdx) & 1
		val |= uint32(bit) << uint(i)
		br.bitPos++
	}
	return val, true
}

func dequantizePhi(raw uint32, bPhi int) float64 {
	return math.Pi * (1.0/float64(uint32(1)<<uint(bPhi)) + float64(raw)/float64(uint32(1)<<uint(bPhi-1)))
}

func dequantizePsi(raw uint32, bPsi int) float64 {
	return math.Pi * (1.0/float64(uint32(1)<<uint(bPsi+2)) + float64(raw)/float64(uint32(1)<<uint(bPsi+1)))
}

func ParseBFI(frame Frame) (*BFIReport, bool, error) {
	if (!frame.IsAction() && !frame.IsActionNoAck()) || frame.Protected {
		return nil, false, nil
	}
	p := frame.Payload
	if len(p) < 5 {
		return nil, false, nil
	}

	category := p[0]
	action := p[1]

	r := &BFIReport{
		TA:    frame.Addr2,
		RA:    frame.Addr1,
		BSSID: frame.BSSID,
	}

	var reportData []byte
	switch {
	case category == categoryVHT && action == actionVHTCompressedBF:
		r.Standard = "VHT"
		ctrl := uint64(p[2]) | uint64(p[3])<<8 | uint64(p[4])<<16
		r.Nc = int(ctrl&0x7) + 1
		r.Nr = int((ctrl>>3)&0x7) + 1
		r.BWIndex = int((ctrl >> 6) & 0x3)
		r.BandwidthMHz = bandwidthFromIndex(r.BWIndex)
		ngIdx := int((ctrl >> 8) & 0x3)
		ngMap := [4]int{1, 2, 4, 0}
		r.Ng = ngMap[ngIdx]
		r.Codebook = int((ctrl >> 10) & 0x1)
		r.FeedbackType = int((ctrl >> 11) & 0x1)
		r.RemainingSegments = int((ctrl >> 12) & 0x7)
		r.FirstSegment = ((ctrl >> 15) & 0x1) == 1
		r.SoundingToken = uint8((ctrl >> 18) & 0x3F)
		reportData = p[5:]

	case category == categoryHE && action == actionHECompressedBF:
		if len(p) < 7 {
			return nil, false, nil
		}
		r.Standard = "HE"
		ctrl := uint64(binary.LittleEndian.Uint32(p[2:6])) | uint64(p[6])<<32
		r.Nc = int(ctrl&0x7) + 1
		r.Nr = int((ctrl>>3)&0x7) + 1
		r.BWIndex = int((ctrl >> 6) & 0x3)
		r.BandwidthMHz = bandwidthFromIndex(r.BWIndex)
		if ((ctrl >> 8) & 0x1) == 0 {
			r.Ng = 4
		} else {
			r.Ng = 16
		}
		r.Codebook = int((ctrl >> 9) & 0x1)
		r.FeedbackType = int((ctrl >> 10) & 0x3)
		r.RemainingSegments = int((ctrl >> 12) & 0x7)
		r.FirstSegment = ((ctrl >> 15) & 0x1) == 1
		r.RUStart = uint8((ctrl >> 16) & 0x7F)
		r.RUEnd = uint8((ctrl >> 23) & 0x7F)
		r.SoundingToken = uint8((ctrl >> 30) & 0x3F)
		reportData = p[7:]

	default:
		return nil, false, nil
	}

	if r.FeedbackType == feedbackCQI || r.Nr < 2 || r.Nc < 1 || r.Nc > r.Nr {
		return r, true, nil
	}

	if r.FirstSegment {
		if len(reportData) < r.Nc {
			return r, true, nil
		}
		r.AvgSNR = make([]float64, r.Nc)
		for i := 0; i < r.Nc; i++ {
			r.AvgSNR[i] = float64(int8(reportData[i]))/4.0 + 22.0
		}
		reportData = reportData[r.Nc:]
	}

	bPhi, bPsi, ok := angleBitWidths(r.FeedbackType, r.Codebook)
	if !ok {
		return r, true, nil
	}

	maxCols := r.Nc
	if r.Nr-1 < maxCols {
		maxCols = r.Nr - 1
	}
	numPairs := 0
	for i := 1; i <= maxCols; i++ {
		numPairs += r.Nr - i
	}
	bitsPerSubcarrier := numPairs * (bPhi + bPsi)
	if bitsPerSubcarrier <= 0 {
		return r, true, nil
	}

	availNs := (len(reportData) * 8) / bitsPerSubcarrier
	ns := expectedSubcarriers(r.Standard, r.BandwidthMHz, r.Ng)
	if ns == 0 || ns > availNs {
		ns = availNs
	}
	if ns <= 0 {
		return r, true, nil
	}

	r.Subcarriers = ns
	r.Phi = make([]float64, 0, ns*numPairs)
	r.Psi = make([]float64, 0, ns*numPairs)

	br := bitReader{data: reportData}
	for sc := 0; sc < ns; sc++ {
		for i := 1; i <= maxCols; i++ {
			count := r.Nr - i
			for j := 0; j < count; j++ {
				raw, ok := br.readLSB(bPhi)
				if !ok {
					return r, true, nil
				}
				r.Phi = append(r.Phi, dequantizePhi(raw, bPhi))
			}
			for j := 0; j < count; j++ {
				raw, ok := br.readLSB(bPsi)
				if !ok {
					return r, true, nil
				}
				r.Psi = append(r.Psi, dequantizePsi(raw, bPsi))
			}
		}
	}

	return r, true, nil
}
