package api

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math"
)

func decodeWAV(s string) ([]byte, error) { return base64.StdEncoding.Strict().DecodeString(s) }
func wavInfo(b []byte) (float64, int, int, error) {
	bad := errors.New("invalid WAV")
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" || int64(binary.LittleEndian.Uint32(b[4:8]))+8 != int64(len(b)) {
		return 0, 0, 0, bad
	}
	rate, channels, bits, format, data, align, byteRate := 0, 0, 0, 0, -1, 0, 0
	pos := 12
	for pos+8 <= len(b) {
		n := int(binary.LittleEndian.Uint32(b[pos+4 : pos+8]))
		start := pos + 8
		if n > len(b)-start {
			return 0, 0, 0, bad
		}
		switch string(b[pos : pos+4]) {
		case "fmt ":
			if n < 16 || format != 0 {
				return 0, 0, 0, bad
			}
			format = int(binary.LittleEndian.Uint16(b[start:]))
			channels = int(binary.LittleEndian.Uint16(b[start+2:]))
			rate = int(binary.LittleEndian.Uint32(b[start+4:]))
			byteRate = int(binary.LittleEndian.Uint32(b[start+8:]))
			align = int(binary.LittleEndian.Uint16(b[start+12:]))
			bits = int(binary.LittleEndian.Uint16(b[start+14:]))
		case "data":
			if data != -1 {
				return 0, 0, 0, bad
			}
			data = n
		}
		pos = start + n + n%2
		if pos > len(b) {
			return 0, 0, 0, bad
		}
	}
	if pos != len(b) || byteRate != rate*align || format != 1 || channels < 1 || channels > 2 || bits != 16 || rate < 8000 || rate > 48000 || align != channels*2 || data <= 0 || data%align != 0 {
		return 0, 0, 0, bad
	}
	frames := data / align
	seconds := float64(frames) / float64(rate)
	return seconds, rate, frames, nil
}

// trimWAV emits a canonical PCM16 WAV and discards metadata outside the samples.
func trimWAV(b []byte, start, end float64) ([]byte, error) {
	duration, rate, frames, err := wavInfo(b)
	if err != nil {
		return nil, err
	}
	bad := errors.New("invalid trim range")
	if math.IsNaN(start) || math.IsNaN(end) || math.IsInf(start, 0) || math.IsInf(end, 0) || start < 0 || end > duration || end <= start {
		return nil, bad
	}
	first, last := int(math.Floor(start*float64(rate))), int(math.Floor(end*float64(rate)))
	// Division/multiplication can round an exact duration below its final frame.
	if end == duration {
		last = frames
	}
	if first < 0 || last > frames || first >= last {
		return nil, bad
	}
	var format, samples []byte
	for pos := 12; pos+8 <= len(b); {
		n := int(binary.LittleEndian.Uint32(b[pos+4:]))
		begin := pos + 8
		switch string(b[pos : pos+4]) {
		case "fmt ":
			format = b[begin : begin+16]
		case "data":
			samples = b[begin : begin+n]
		}
		pos = begin + n + n%2
	}
	align := int(binary.LittleEndian.Uint16(format[12:]))
	samples = samples[first*align : last*align]
	out := make([]byte, 44+len(samples))
	copy(out, "RIFF")
	binary.LittleEndian.PutUint32(out[4:], uint32(len(out)-8))
	copy(out[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(out[16:], 16)
	copy(out[20:], format)
	copy(out[36:], "data")
	binary.LittleEndian.PutUint32(out[40:], uint32(len(samples)))
	copy(out[44:], samples)
	return out, nil
}
