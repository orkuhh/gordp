package encoding

import (
	"errors"
	"io"
)

// Per reading functions

func readByte(r io.Reader) (uint8, error) {
	if br, ok := r.(io.ByteReader); ok {
		return br.ReadByte()
	}
	var b [1]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return 0, err
	}
	return b[0], nil
}

func readUint16BE(r io.Reader) (uint16, error) {
	var b [2]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return 0, err
	}
	return uint16(b[0])<<8 | uint16(b[1]), nil
}

func readUint32BE(r io.Reader) (uint32, error) {
	var b [4]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return 0, err
	}
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3]), nil
}

// PerReadChoice reads a single PER choice octet.
func PerReadChoice(r io.Reader) (uint8, error) {
	return readByte(r)
}

// PerReadLength reads an unfragmented PER length determinant.
func PerReadLength(r io.Reader) (int, error) {
	octet, err := readByte(r)
	if err != nil {
		return 0, err
	}

	if octet&0x80 == 0 {
		return int(octet), nil
	}
	if octet&0xC0 == 0xC0 {
		return 0, errors.New("encoding: per fragmented length not supported")
	}

	octet &^= 0xC0
	size := int(octet) << 8

	octet, err = readByte(r)
	if err != nil {
		return 0, err
	}

	size += int(octet)

	return size, nil
}

// PerReadObjectIdentifier reads a PER-encoded 6-arc OID and reports whether it equals oid.
func PerReadObjectIdentifier(oid [6]byte, r io.Reader) (bool, error) {
	size, err := PerReadLength(r)
	if err != nil {
		return false, err
	}

	if size != 5 {
		return false, nil
	}

	t12, err := readByte(r)
	if err != nil {
		return false, err
	}

	var aOid [6]byte
	aOid[0] = t12 >> 4
	aOid[1] = t12 & 0x0f

	for i := 2; i <= 5; i++ {
		aOid[i], err = readByte(r)
		if err != nil {
			return false, err
		}
	}

	for i := 0; i < len(aOid); i++ {
		if oid[i] != aOid[i] {
			return false, nil
		}
	}

	return true, nil
}

// PerReadInteger16 reads a PER constrained 16-bit integer offset by minimum.
func PerReadInteger16(minimum uint16, r io.Reader) (uint16, error) {
	num, err := readUint16BE(r)
	if err != nil {
		return 0, err
	}
	num += minimum
	return num, nil
}

// PerReadInteger reads a length-prefixed unsigned PER integer (1, 2, or 4 bytes).
func PerReadInteger(r io.Reader) (int, error) {
	size, err := PerReadLength(r)
	if err != nil {
		return 0, err
	}

	switch size {
	case 1:
		num, err := readByte(r)
		if err != nil {
			return 0, err
		}
		return int(num), nil
	case 2:
		num, err := readUint16BE(r)
		if err != nil {
			return 0, err
		}
		return int(num), nil
	case 4:
		num, err := readUint32BE(r)
		if err != nil {
			return 0, err
		}
		return int(num), nil
	default:
		return 0, errors.New("encoding: bad integer length")
	}
}

// PerReadEnumerates reads a single PER enumerated octet.
func PerReadEnumerates(r io.Reader) (uint8, error) {
	return readByte(r)
}

// PerReadNumberOfSet reads a single PER set count octet.
func PerReadNumberOfSet(r io.Reader) (uint8, error) {
	return readByte(r)
}

// PerReadOctetStream reads a PER octet string with minimum length minValue and
// reports whether it matches octetStream.
func PerReadOctetStream(octetStream []byte, minValue int, r io.Reader) (bool, error) {
	if minValue < 0 {
		return false, errors.New("encoding: negative min value")
	}

	length, err := PerReadLength(r)
	if err != nil {
		return false, err
	}

	size := length + minValue
	if size != len(octetStream) {
		return false, nil
	}

	for i := 0; i < size; i++ {
		c, err := readByte(r)
		if err != nil {
			return false, err
		}

		if octetStream[i] != c {
			return false, nil
		}
	}

	return true, nil
}

// PER writing functions

// PerWriteChoice writes a single PER choice octet to w.
func PerWriteChoice(choice uint8, w io.Writer) {
	var b [1]byte
	b[0] = choice
	_, _ = w.Write(b[:])
}

// PerWriteObjectIdentifier writes a PER-encoded 6-arc object identifier to w.
func PerWriteObjectIdentifier(oid [6]byte, w io.Writer) {
	var b [6]byte
	b[0] = 5 // PER length determinant for the 5 OID content bytes
	b[1] = (oid[0] << 4) | (oid[1] & 0x0f)
	b[2] = oid[2]
	b[3] = oid[3]
	b[4] = oid[4]
	b[5] = oid[5]
	_, _ = w.Write(b[:])
}

// PerWriteLength writes an unfragmented PER length determinant to w.
func PerWriteLength(value uint16, w io.Writer) {
	if value > 0x7f {
		var b [2]byte
		b[0] = byte(value>>8) | 0x80
		b[1] = byte(value)
		_, _ = w.Write(b[:])
		return
	}

	var b [1]byte
	b[0] = byte(value)
	_, _ = w.Write(b[:])
}

// PerWriteSelection writes a single PER selection octet to w.
func PerWriteSelection(selection uint8, w io.Writer) {
	var b [1]byte
	b[0] = selection
	_, _ = w.Write(b[:])
}

// PerWriteNumericString writes a PER-encoded numeric string with minimum length minValue to w.
func PerWriteNumericString(nStr string, minValue int, w io.Writer) {
	if minValue < 0 {
		minValue = 0
	}
	length := len(nStr)
	mLength := max(length-minValue, 0)

	PerWriteLength(uint16(mLength), w) // #nosec G115

	var buf [64]byte
	n := 0
	digit := func(b byte) byte {
		if b >= '0' && b <= '9' {
			return b - '0'
		}
		return 0
	}

	for i := 0; i < length; i += 2 {
		c1 := digit(nStr[i])
		var c2 byte
		if i+1 < length {
			c2 = digit(nStr[i+1])
		}
		if n == len(buf) {
			_, _ = w.Write(buf[:n])
			n = 0
		}
		buf[n] = (c1 << 4) | c2
		n++
	}
	if n > 0 {
		_, _ = w.Write(buf[:n])
	}
}

// PerWritePadding writes length zero bytes to w when length is positive.
func PerWritePadding(length int, w io.Writer) {
	if length <= 0 {
		return
	}
	var zeros [64]byte
	for length > 0 {
		n := length
		if n > len(zeros) {
			n = len(zeros)
		}
		_, _ = w.Write(zeros[:n])
		length -= n
	}
}

// PerWriteNumberOfSet writes a single PER set count octet to w.
func PerWriteNumberOfSet(numberOfSet uint8, w io.Writer) {
	var b [1]byte
	b[0] = numberOfSet
	_, _ = w.Write(b[:])
}

// PerWriteOctetStream writes a PER-encoded octet stream with minimum length minValue to w.
func PerWriteOctetStream(oStr string, minValue int, w io.Writer) {
	if minValue < 0 {
		minValue = 0
	}
	length := len(oStr)
	mLength := max(length-minValue, 0)

	PerWriteLength(uint16(mLength), w) // #nosec G115
	_, _ = io.WriteString(w, oStr)
}

// PerWriteInteger writes a length-prefixed unsigned PER integer to w.
func PerWriteInteger(value int, w io.Writer) {
	if value <= 0xff {
		PerWriteLength(1, w)
		var b [1]byte
		b[0] = uint8(value) // #nosec G115
		_, _ = w.Write(b[:])
		return
	}

	if value <= 0xffff {
		PerWriteLength(2, w)
		var b [2]byte
		b[0] = uint8(value >> 8) // #nosec G115
		b[1] = uint8(value)      // #nosec G115
		_, _ = w.Write(b[:])
		return
	}

	PerWriteLength(4, w)
	var b [4]byte
	b[0] = uint8(value >> 24) // #nosec G115
	b[1] = uint8(value >> 16) // #nosec G115
	b[2] = uint8(value >> 8)  // #nosec G115
	b[3] = uint8(value)       // #nosec G115
	_, _ = w.Write(b[:])
}

// PerWriteInteger16 writes value minus minimum as a big-endian 16-bit integer to w.
func PerWriteInteger16(value, minimum uint16, w io.Writer) {
	value -= minimum

	var b [2]byte
	b[0] = uint8(value >> 8)
	b[1] = uint8(value)
	_, _ = w.Write(b[:])
}
