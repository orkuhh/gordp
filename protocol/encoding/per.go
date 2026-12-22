package encoding

import (
	"encoding/binary"
	"errors"
	"io"
)

// PER reading functions

// PerReadChoice reads a single PER choice octet.
func PerReadChoice(r io.Reader) (uint8, error) {
	var choice uint8
	if err := binary.Read(r, binary.BigEndian, &choice); err != nil {
		return 0, err
	}
	return choice, nil
}

// PerReadLength reads an unfragmented PER length determinant.
func PerReadLength(r io.Reader) (int, error) {
	var (
		octet uint8
		size  int
		err   error
	)

	if err = binary.Read(r, binary.BigEndian, &octet); err != nil {
		return 0, err
	}

	if octet&0x80 == 0 {
		return int(octet), nil
	}
	if octet&0xC0 == 0xC0 {
		return 0, errors.New("encoding: per fragmented length not supported")
	}

	octet &^= 0xC0
	size = int(octet) << 8

	if err = binary.Read(r, binary.BigEndian, &octet); err != nil {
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

	var t12 uint8
	err = binary.Read(r, binary.BigEndian, &t12)
	if err != nil {
		return false, err
	}

	aOid := make([]byte, 6)
	aOid[0] = t12 >> 4
	aOid[1] = t12 & 0x0f

	for i := 2; i <= 5; i++ {
		err = binary.Read(r, binary.BigEndian, &aOid[i])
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
	var num uint16

	if err := binary.Read(r, binary.BigEndian, &num); err != nil {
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
		var num uint8
		if err = binary.Read(r, binary.BigEndian, &num); err != nil {
			return 0, err
		}
		return int(num), nil
	case 2:
		var num uint16
		if err = binary.Read(r, binary.BigEndian, &num); err != nil {
			return 0, err
		}
		return int(num), nil
	case 4:
		var num uint32
		if err = binary.Read(r, binary.BigEndian, &num); err != nil {
			return 0, err
		}
		return int(num), nil
	default:
		return 0, errors.New("encoding: bad integer length")
	}
}

// PerReadEnumerates reads a single PER enumerated octet.
func PerReadEnumerates(r io.Reader) (uint8, error) {
	var num uint8
	if err := binary.Read(r, binary.BigEndian, &num); err != nil {
		return 0, err
	}
	return num, nil
}

// PerReadNumberOfSet reads a single PER set count octet.
func PerReadNumberOfSet(r io.Reader) (uint8, error) {
	var num uint8
	if err := binary.Read(r, binary.BigEndian, &num); err != nil {
		return 0, err
	}
	return num, nil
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

	var c uint8

	for i := 0; i < size; i++ {
		if err = binary.Read(r, binary.BigEndian, &c); err != nil {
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
	_, _ = w.Write([]byte{
		choice,
	})
}

// PerWriteObjectIdentifier writes a PER-encoded 6-arc object identifier to w.
func PerWriteObjectIdentifier(oid [6]byte, w io.Writer) {
	PerWriteLength(5, w)

	_, _ = w.Write([]byte{
		(oid[0] << 4) | (oid[1] & 0x0f),
		oid[2],
		oid[3],
		oid[4],
		oid[5],
	})
}

// PerWriteLength writes an unfragmented PER length determinant to w.
func PerWriteLength(value uint16, w io.Writer) {
	if value > 0x7f {
		_ = binary.Write(w, binary.BigEndian, value|0x8000)
		return
	}

	_, _ = w.Write([]byte{uint8(value)})
}

// PerWriteSelection writes a single PER selection octet to w.
func PerWriteSelection(selection uint8, w io.Writer) {
	_, _ = w.Write([]byte{
		selection,
	})
}

// PerWriteNumericString writes a PER-encoded numeric string with minimum length minValue to w.
func PerWriteNumericString(nStr string, minValue int, w io.Writer) {
	if minValue < 0 {
		minValue = 0
	}
	length := len(nStr)
	mLength := max(length-minValue, 0)

	result := make([]byte, 0, (length+1)/2)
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
		result = append(result, (c1<<4)|c2)
	}

	PerWriteLength(uint16(mLength), w) // #nosec G115
	_, _ = w.Write(result)
}

// PerWritePadding writes length zero bytes to w when length is positive.
func PerWritePadding(length int, w io.Writer) {
	if length <= 0 {
		return
	}
	_, _ = w.Write(make([]byte, length))
}

// PerWriteNumberOfSet writes a single PER set count octet to w.
func PerWriteNumberOfSet(numberOfSet uint8, w io.Writer) {
	_, _ = w.Write([]byte{numberOfSet})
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
		_, _ = w.Write([]byte{uint8(value)}) // #nosec G115

		return
	}

	if value <= 0xffff {
		PerWriteLength(2, w)
		_ = binary.Write(w, binary.BigEndian, uint16(value)) // #nosec G115

		return
	}

	PerWriteLength(4, w)
	_ = binary.Write(w, binary.BigEndian, uint32(value)) // #nosec G115
}

// PerWriteInteger16 writes value minus minimum as a big-endian 16-bit integer to w.
func PerWriteInteger16(value, minimum uint16, w io.Writer) {
	value -= minimum

	_ = binary.Write(w, binary.BigEndian, value)
}
