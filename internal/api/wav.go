package api

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
)

func decodeWAV(s string) ([]byte, error) { return base64.StdEncoding.Strict().DecodeString(s) }
func wavInfo(b []byte, reference bool) (float64, int, int, error) {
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
	if reference && (seconds < 1 || seconds > 30) {
		return 0, 0, 0, bad
	}
	return seconds, rate, frames, nil
}
