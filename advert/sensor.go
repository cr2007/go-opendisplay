package advert

import (
	"bytes"
	"fmt"
	"math"
)

// SHT40 block layout in the v1 dynamic data. The firmware writes a 24-bit
// little-endian word: (rh_deci & 0x3FF) | ((t_deci + 400) << 10).
const (
	SHT40Length           = 3
	SHT40DefaultStartByte = 7 // firmware default slot
	SHT40MaxStartByte     = 8
)

// SHT40Reading is one decoded SHT40 measurement.
type SHT40Reading struct {
	StartByte       int
	TemperatureC    float64
	HumidityPercent float64
	Raw             []byte
}

// DecodeSHT40 decodes a 3-byte SHT40 block. The result is false when the
// block holds no valid measurement: 00 00 00 (never written), FF FF FF (read
// failure), or a value outside the sensor range. A block that is not 3 bytes
// is an error.
func DecodeSHT40(raw []byte, startByte int) (SHT40Reading, bool, error) {
	if len(raw) != SHT40Length {
		return SHT40Reading{}, false, fmt.Errorf("advert: SHT40 block must be %d bytes, got %d", SHT40Length, len(raw))
	}
	packed := uint32(raw[0]) | uint32(raw[1])<<8 | uint32(raw[2])<<16
	if packed == 0 || packed == 0xffffff {
		return SHT40Reading{}, false, nil
	}
	rh := packed & 0x3ff
	t := (packed >> 10) & 0x7ff
	if rh > 1000 || t > 1650 {
		return SHT40Reading{}, false, nil
	}
	return SHT40Reading{
		StartByte:       startByte,
		TemperatureC:    float64(int(t)-400) / 10.0,
		HumidityPercent: float64(rh) / 10.0,
		Raw:             bytes.Clone(raw),
	}, true, nil
}

// SHT40 decodes the SHT40 block at start (0 to 8). Use the sensor's
// msd_data_start_byte from the device config, or SHT40DefaultStartByte.
// The result is false for a legacy or unconfigured payload, a start out of
// range, or no valid measurement.
func (a Advertisement) SHT40(start int) (SHT40Reading, bool) {
	if !a.slots() || start < 0 || start > SHT40MaxStartByte || start+SHT40Length > len(a.DynamicData) {
		return SHT40Reading{}, false
	}
	r, ok, _ := DecodeSHT40(a.DynamicData[start:start+SHT40Length], start)
	return r, ok
}

// Battery chemistry values (CapacityEstimator in the device config).
const (
	ChemistryLiIon          = 1
	ChemistryLiFePO4        = 2
	ChemistrySupercap       = 3
	ChemistryLithiumPrimary = 4
	ChemistrySeeedLiIon     = 5
)

// SOC tables: (millivolts, percent), sorted from high to low voltage.
var socTables = map[int][][2]int{
	ChemistryLiIon: {
		{4200, 100}, {4150, 95}, {4110, 90}, {4080, 85}, {4020, 80}, {3980, 75}, {3950, 70},
		{3910, 65}, {3870, 60}, {3830, 55}, {3790, 50}, {3750, 45}, {3710, 40}, {3670, 35},
		{3630, 30}, {3590, 25}, {3550, 20}, {3490, 15}, {3430, 10}, {3350, 5}, {3000, 0},
	},
	ChemistryLiFePO4: {
		{3650, 100}, {3400, 90}, {3350, 80}, {3320, 70}, {3290, 60}, {3270, 50},
		{3250, 40}, {3220, 30}, {3200, 20}, {3000, 10}, {2500, 0},
	},
	ChemistryLithiumPrimary: {{3000, 100}, {2600, 0}},
	ChemistrySupercap:       {{4500, 100}, {3000, 0}},
	ChemistrySeeedLiIon: {
		{4150, 100}, {4055, 95}, {3960, 90}, {3935, 85}, {3910, 80}, {3880, 75}, {3850, 70},
		{3825, 65}, {3800, 60}, {3775, 55}, {3750, 50}, {3715, 45}, {3680, 40}, {3630, 35},
		{3580, 30}, {3535, 25}, {3490, 20}, {3450, 15}, {3410, 10}, {3300, 5}, {3270, 0},
	},
}

// VoltageToPercent estimates the state of charge (0 to 100) of one cell at
// rest by linear interpolation. The result is false for an unknown chemistry.
func VoltageToPercent(mv, chemistry int) (int, bool) {
	t, ok := socTables[chemistry]
	if !ok {
		return 0, false
	}
	if mv >= t[0][0] {
		return t[0][1], true
	}
	if mv <= t[len(t)-1][0] {
		return t[len(t)-1][1], true
	}
	for i := 0; i < len(t)-1; i++ {
		hi, lo := t[i], t[i+1]
		if lo[0] <= mv && mv <= hi[0] {
			ratio := float64(mv-lo[0]) / float64(hi[0]-lo[0])
			// Python round() rounds half to even.
			return int(math.RoundToEven(float64(lo[1]) + ratio*float64(hi[1]-lo[1]))), true
		}
	}
	return 0, true
}
