package encoding

import (
	"encoding/binary"
	"errors"
	"io"
)

// PER reading functions

func PerReadChoice(r io.Reader) (uint8, error) {
	var choice uint8
	if err := binary.Read(r, binary.BigEndian, &choice); err != nil {
		return 0, err
	}
	return choice, nil
}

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

func PerReadInteger16(minimum uint16, r io.Reader) (uint16, error) {
	var num uint16

	if err := binary.Read(r, binary.BigEndian, &num); err != nil {
		return 0, err
	}

	num += minimum

	return num, nil
}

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

func PerReadEnumerates(r io.Reader) (uint8, error) {
	var num uint8
	if err := binary.Read(r, binary.BigEndian, &num); err != nil {
		return 0, err
	}
	return num, nil
}

func PerReadNumberOfSet(r io.Reader) (uint8, error) {
	var num uint8
	if err := binary.Read(r, binary.BigEndian, &num); err != nil {
		return 0, err
	}
	return num, nil
}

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

func PerWriteChoice(choice uint8, w io.Writer) {
	_, _ = w.Write([]byte{
		choice,
	})
}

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

func PerWriteLength(value uint16, w io.Writer) {
	if value > 0x7f {
		_ = binary.Write(w, binary.BigEndian, value|0x8000)
		return
	}

	_, _ = w.Write([]byte{uint8(value)})
}

func PerWriteSelection(selection uint8, w io.Writer) {
	_, _ = w.Write([]byte{
		selection,
	})
}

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

func PerWritePadding(length int, w io.Writer) {
	if length <= 0 {
		return
	}
	_, _ = w.Write(make([]byte, length))
}

func PerWriteNumberOfSet(numberOfSet uint8, w io.Writer) {
	_, _ = w.Write([]byte{numberOfSet})
}

func PerWriteOctetStream(oStr string, minValue int, w io.Writer) {
	if minValue < 0 {
		minValue = 0
	}
	length := len(oStr)
	mLength := max(length-minValue, 0)

	PerWriteLength(uint16(mLength), w) // #nosec G115
	_, _ = io.WriteString(w, oStr)
}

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

func PerWriteInteger16(value, minimum uint16, w io.Writer) {
	value -= minimum

	_ = binary.Write(w, binary.BigEndian, value)
}
