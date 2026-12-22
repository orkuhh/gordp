package encoding

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
)

// BER reading functions

// BerReadApplicationTag reads a constructed application-class BER tag byte pair.
func BerReadApplicationTag(r io.Reader) (uint8, error) {
	var (
		identifier uint8
		tag        uint8
		err        error
	)

	err = binary.Read(r, binary.BigEndian, &identifier)
	if err != nil {
		return 0, err
	}

	if identifier != (ClassApplication|PCConstruct)|TagMask {
		return 0, errors.New("encoding: invalid application tag")
	}

	err = binary.Read(r, binary.BigEndian, &tag)
	if err != nil {
		return 0, err
	}

	return tag, nil
}

// BerReadLength reads a BER definite length (short form or 1/2-byte long form).
func BerReadLength(r io.Reader) (uint16, error) {
	var (
		ret  uint16
		size uint8
		err  error
	)

	err = binary.Read(r, binary.BigEndian, &size)
	if err != nil {
		return 0, err
	}

	if size&0x80 > 0 {
		size = size &^ 0x80

		switch size {
		case 1:
			err = binary.Read(r, binary.BigEndian, &size)
			if err != nil {
				return 0, err
			}
			ret = uint16(size)
		case 2:
			err = binary.Read(r, binary.BigEndian, &ret)
			if err != nil {
				return 0, err
			}
		default:
			return 0, errors.New("encoding: ber length must be 1 or 2 bytes")
		}
	} else {
		ret = uint16(size)
	}

	return ret, nil
}

func berPC(pc bool) uint8 {
	if pc {
		return PCConstruct
	}
	return PCPrimitive
}

// BerReadUniversalTag reads one byte and reports whether it matches the given
// universal BER tag and primitive/constructed flag.
func BerReadUniversalTag(tag uint8, pc bool, r io.Reader) (bool, error) {
	var bb uint8

	err := binary.Read(r, binary.BigEndian, &bb)
	if err != nil {
		return false, err
	}

	return bb == (ClassUniversal|berPC(pc))|(TagMask&tag), nil
}

// BerReadEnumerated reads a single-byte BER enumerated value.
func BerReadEnumerated(r io.Reader) (uint8, error) {
	universalTag, err := BerReadUniversalTag(TagEnumerated, false, r)
	if err != nil {
		return 0, err
	}

	if !universalTag {
		return 0, errors.New("encoding: invalid ber tag")
	}

	length, err := BerReadLength(r)
	if err != nil {
		return 0, err
	}

	if length != 1 {
		return 0, fmt.Errorf("encoding: unexpected enumerated length %d, want 1", length)
	}

	var enumerated uint8
	if err = binary.Read(r, binary.BigEndian, &enumerated); err != nil {
		return 0, err
	}
	return enumerated, nil
}

// BerReadInteger reads a signed two's-complement BER integer.
func BerReadInteger(r io.Reader) (int, error) {
	universalTag, err := BerReadUniversalTag(TagInteger, false, r)
	if err != nil {
		return 0, err
	}

	if !universalTag {
		return 0, errors.New("encoding: bad integer tag")
	}

	size, err := BerReadLength(r)
	if err != nil {
		return 0, err
	}

	if size == 0 || int(size) > strconv.IntSize/8 {
		return 0, errors.New("encoding: wrong integer size")
	}

	var buf [8]byte
	if _, err = io.ReadFull(r, buf[:size]); err != nil {
		return 0, err
	}

	var v int64
	if buf[0]&0x80 != 0 {
		v = -1
	}
	for i := uint16(0); i < size; i++ {
		v = (v << 8) | int64(buf[i])
	}
	return int(v), nil
}

// BerReadInteger16 reads a 16-bit integer in BER format.
func BerReadInteger16(r io.Reader) (uint16, error) {
	universalTag, err := BerReadUniversalTag(TagInteger, false, r)
	if err != nil {
		return 0, err
	}

	if !universalTag {
		return 0, errors.New("encoding: bad integer tag")
	}

	size, err := BerReadLength(r)
	if err != nil {
		return 0, err
	}

	if size != 2 {
		return 0, errors.New("encoding: expected 2-byte integer")
	}

	var num uint16
	if err = binary.Read(r, binary.BigEndian, &num); err != nil {
		return 0, err
	}
	return num, nil
}

// BER writing functions - writes to bytes.Buffer which doesn't fail
//
//nolint:errcheck

// BerWriteBoolean writes a BER-encoded boolean value to w.
func BerWriteBoolean(b bool, w io.Writer) {
	bb := uint8(0)
	if b {
		bb = uint8(0xff)
	}
	_, _ = w.Write([]byte{0x01}) // tag boolean
	BerWriteLength(1, w)
	_, _ = w.Write([]byte{bb})
}

// BerWriteInteger writes a minimal signed two's-complement BER integer to w.
func BerWriteInteger(n int, w io.Writer) {
	_, _ = w.Write([]byte{0x02}) // tag integer
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(int64(n)))
	start := 0
	for start < len(buf)-1 {
		if (buf[start] == 0x00 && buf[start+1]&0x80 == 0) ||
			(buf[start] == 0xFF && buf[start+1]&0x80 != 0) {
			start++
			continue
		}
		break
	}
	encoded := buf[start:]
	BerWriteLength(len(encoded), w)
	_, _ = w.Write(encoded)
}

// BerWriteInteger16 writes a 16-bit integer in BER format.
func BerWriteInteger16(n uint16, w io.Writer) {
	_, _ = w.Write([]byte{0x02}) // tag integer
	BerWriteLength(2, w)
	_ = binary.Write(w, binary.BigEndian, n)
}

// BerWriteOctetString writes a BER-encoded octet string to w.
func BerWriteOctetString(str []byte, w io.Writer) {
	_, _ = w.Write([]byte{0x04}) // tag octet string
	BerWriteLength(len(str), w)
	_, _ = w.Write(str)
}

// BerWriteSequence writes a BER-encoded sequence wrapping data to w.
func BerWriteSequence(data []byte, w io.Writer) {
	_, _ = w.Write([]byte{0x30}) // tag sequence
	BerWriteLength(len(data), w)
	_, _ = w.Write(data)
}

// BerWriteApplicationTag writes a BER application tag and content length to w.
func BerWriteApplicationTag(tag uint8, size int, w io.Writer) {
	if tag > 30 {
		_, _ = w.Write([]byte{
			0x7f, // leading octet for tags with number greater than or equal to 31
			tag,
		})
		BerWriteLength(size, w)
	} else {
		_, _ = w.Write([]byte{tag})
		BerWriteLength(size, w)
	}
}

// BerWriteLength writes a BER definite length value to w.
func BerWriteLength(size int, w io.Writer) {
	if size > 0xff {
		// Long form: 0x82 means 2 bytes follow
		_, _ = w.Write([]byte{0x82})
		_ = binary.Write(w, binary.BigEndian, uint16(size)) // #nosec G115
	} else if size > 0x7f {
		// Long form: 0x81 means 1 byte follows
		_, _ = w.Write([]byte{0x81, uint8(size)})
	} else {
		// Short form: size directly in length octet
		_, _ = w.Write([]byte{uint8(size)}) // #nosec G115
	}
}
