package rdp

import (
	"encoding/binary"
	"fmt"
)

// Bulk compression (MS-RDPBCGR 3.1.8): fast-path updates and slow-path
// data PDUs share one history, in the order the server sent them, so every
// one has to go through it, those the client skips too.

// shareDataHeaderLen is the share control and share data headers: a data
// PDU's body comes after (TS_SHAREDATAHEADER).
const shareDataHeaderLen = 18

const maxDecompressBufRetain = 256 << 10

// decompressData returns a slow-path PDU of the I/O channel with its body
// decompressed, if it's a data PDU compressed, and as it was otherwise.
func (c *Client) decompressData(data []byte) ([]byte, error) {
	le := binary.LittleEndian
	// PDUTYPE_DATAPDU, in the share control header's type.
	if len(data) < shareDataHeaderLen || le.Uint16(data[2:])&0xf != 7 {
		return data, nil
	}
	flags := data[15]
	if flags == 0 {
		return data, nil
	}
	body, err := c.bulk.Decompress(data[shareDataHeaderLen:], flags)
	if err != nil {
		return nil, fmt.Errorf("slow-path PDU (flags %#x, %d bytes): %w", flags, len(data)-shareDataHeaderLen, err)
	}
	need := shareDataHeaderLen + len(body)
	var out []byte
	if cap(c.slowOutBuf) >= need {
		out = c.slowOutBuf[:need]
	} else {
		out = make([]byte, need)
		if need <= maxDecompressBufRetain {
			c.slowOutBuf = out
		}
	}
	copy(out[:shareDataHeaderLen], data[:shareDataHeaderLen])
	copy(out[shareDataHeaderLen:], body)
	le.PutUint16(out, uint16(min(len(out), 0xffff))) // #nosec G115 -- capped
	out[15] = 0
	le.PutUint16(out[16:], 0)
	return out, nil
}
