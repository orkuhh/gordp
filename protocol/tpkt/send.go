package tpkt

import (
	"encoding/binary"
	"fmt"
	"io"
)

// txBatchLimit bounds both the number of bytes coalesced into a single Write
// and the capacity of the retained transmit buffer, so a large multi-chunk
// send never allocates an unbounded scratch buffer.
const txBatchLimit = 256 << 10

// Send writes pduData wrapped in a 4-byte TPKT header.
func (p *Protocol) Send(pduData []byte) error {
	return p.SendChunks(nil, pduData)
}

// writeFull writes buf completely, looping over short writes without an error
// and reporting a sticky write error.
func writeFull(w io.Writer, buf []byte) error {
	for len(buf) > 0 {
		n, err := w.Write(buf)
		if n < 0 || n > len(buf) {
			return fmt.Errorf("tpkt: invalid write count %d for %d bytes", n, len(buf))
		}
		buf = buf[n:]
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

// ensureTxCap grows the reusable transmit buffer to hold at least n bytes,
// capping growth at txBatchLimit for frames that fit in one batch and
// preserving any bytes already appended to the current batch.
func (p *Protocol) ensureTxCap(n int) {
	if cap(p.txBuf) >= n {
		return
	}
	newCap := cap(p.txBuf) * 2
	if newCap < 4096 {
		newCap = 4096
	}
	if newCap < n {
		newCap = n
	}
	if newCap > txBatchLimit && n <= txBatchLimit {
		newCap = txBatchLimit
	}
	newBuf := make([]byte, newCap)
	copy(newBuf, p.txBuf[:p.txUsed])
	p.txBuf = newBuf
}

// flushTxLocked writes p.txBuf[:p.txUsed] in one Write call and resets the
// pending-bytes count before writing so a failed or partial write never leaves
// stale bytes queued for the next caller. Caller must hold p.txMu.
func (p *Protocol) flushTxLocked() error {
	if p.txUsed == 0 {
		return nil
	}
	n := p.txUsed
	p.txUsed = 0
	err := writeFull(p.conn, p.txBuf[:n])
	if cap(p.txBuf) > txBatchLimit {
		p.txBuf = nil
	}
	return err
}

// TxBatch accumulates multiple TPKT packets in the protocol's reusable
// transmit buffer and flushes them in bounded Write calls. BeginBatch holds
// p.txMu until Flush is called, so callers must always call Flush.
type TxBatch struct {
	p      *Protocol
	active bool
}

// BeginBatch locks the transmit path and starts a batch of TPKT packets.
// The returned TxBatch must be finished with Flush.
func (p *Protocol) BeginBatch() TxBatch {
	p.txMu.Lock()
	p.txUsed = 0
	return TxBatch{p: p, active: true}
}

// AppendFixedHeaders frames one TPKT packet with up to three stack-value
// protocol headers and appends it to the batch, flushing the batch first when
// appending would exceed the bounded batch size.
func (b *TxBatch) AppendFixedHeaders(h1 [3]byte, h1Len int, h2 [8]byte, h2Len int, h3 [18]byte, h3Len int, payload []byte) error {
	if b == nil || !b.active || b.p == nil {
		return fmt.Errorf("tpkt: batch is not active")
	}
	if h1Len < 0 || h1Len > len(h1) || h2Len < 0 || h2Len > len(h2) || h3Len < 0 || h3Len > len(h3) {
		return fmt.Errorf("tpkt: invalid header lengths (%d, %d, %d)", h1Len, h2Len, h3Len)
	}
	total := headerLen + h1Len + h2Len + h3Len + len(payload)
	if total > 0xffff {
		return fmt.Errorf("TPKT packet too large: %d bytes", total)
	}
	p := b.p
	if p.txUsed > 0 && p.txUsed+total > txBatchLimit {
		if err := p.flushTxLocked(); err != nil {
			return err
		}
	}
	p.ensureTxCap(p.txUsed + total)
	buf := p.txBuf[p.txUsed : p.txUsed+total]
	buf[0] = 0x03
	buf[1] = 0x00
	binary.BigEndian.PutUint16(buf[2:4], uint16(total))
	pos := headerLen
	if h1Len > 0 {
		copy(buf[pos:], h1[:h1Len])
		pos += h1Len
	}
	if h2Len > 0 {
		copy(buf[pos:], h2[:h2Len])
		pos += h2Len
	}
	if h3Len > 0 {
		copy(buf[pos:], h3[:h3Len])
		pos += h3Len
	}
	copy(buf[pos:], payload)
	p.txUsed += total
	return nil
}

// Flush writes any buffered packets and releases the transmit lock. It is
// safe to call Flush more than once; only the first call flushes and unlocks.
// The lock is released even if the underlying Write panics.
func (b *TxBatch) Flush() error {
	if b == nil || !b.active {
		return nil
	}
	b.active = false
	p := b.p
	defer p.txMu.Unlock()
	return p.flushTxLocked()
}

// Discard releases an active batch without writing any buffered packets. It
// is a safe no-op after Flush has already completed. Discard is intended for
// deferred cleanup so the transmit lock is released if a Write panics or a
// send exits early.
func (b *TxBatch) Discard() {
	if b == nil || !b.active {
		return
	}
	b.active = false
	p := b.p
	p.txUsed = 0
	if cap(p.txBuf) > txBatchLimit {
		p.txBuf = nil
	}
	p.txMu.Unlock()
}

// SendChunks writes a TPKT header, optional protocol header, and payload as a
// single packet into one contiguous write call with zero steady-state allocations.
func (p *Protocol) SendChunks(header, payload []byte) error {
	total := headerLen + len(header) + len(payload)
	if total > 0xffff {
		return fmt.Errorf("TPKT packet too large: %d bytes", total)
	}
	p.txMu.Lock()
	defer p.txMu.Unlock()
	if cap(p.txBuf) < total {
		p.txBuf = make([]byte, total)
	}
	buf := p.txBuf[:total]
	buf[0] = 0x03                                       // TPKT version number
	buf[1] = 0x00                                       // reserved for further study
	binary.BigEndian.PutUint16(buf[2:4], uint16(total)) // #nosec G115 -- checked above
	copy(buf[headerLen:], header)
	copy(buf[headerLen+len(header):], payload)

	return writeFull(p.conn, buf)
}

// SendFixedHeaders writes a TPKT packet with up to three stack-value protocol
// headers (passed by value so callers never heap-escape header arrays) and
// payload in one contiguous write call.
func (p *Protocol) SendFixedHeaders(h1 [3]byte, h1Len int, h2 [8]byte, h2Len int, h3 [18]byte, h3Len int, payload []byte) error {
	if h1Len < 0 || h1Len > len(h1) || h2Len < 0 || h2Len > len(h2) || h3Len < 0 || h3Len > len(h3) {
		return fmt.Errorf("tpkt: invalid header lengths (%d, %d, %d)", h1Len, h2Len, h3Len)
	}
	total := headerLen + h1Len + h2Len + h3Len + len(payload)
	if total > 0xffff {
		return fmt.Errorf("TPKT packet too large: %d bytes", total)
	}
	p.txMu.Lock()
	defer p.txMu.Unlock()
	if cap(p.txBuf) < total {
		p.txBuf = make([]byte, total)
	}
	buf := p.txBuf[:total]
	buf[0] = 0x03
	buf[1] = 0x00
	binary.BigEndian.PutUint16(buf[2:4], uint16(total)) // #nosec G115 -- checked above
	pos := headerLen
	if h1Len > 0 {
		copy(buf[pos:], h1[:h1Len])
		pos += h1Len
	}
	if h2Len > 0 {
		copy(buf[pos:], h2[:h2Len])
		pos += h2Len
	}
	if h3Len > 0 {
		copy(buf[pos:], h3[:h3Len])
		pos += h3Len
	}
	copy(buf[pos:], payload)

	return writeFull(p.conn, buf)
}
