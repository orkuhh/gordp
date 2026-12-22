package codec

import (
	"encoding/binary"
	"unicode/utf16"
)

// Encode converts a string to UTF-16LE encoded bytes.
func Encode(s string) []byte {
	u := utf16.Encode([]rune(s))
	out := make([]byte, len(u)*2)
	for i, ch := range u {
		binary.LittleEndian.PutUint16(out[i*2:], ch)
	}
	return out
}
