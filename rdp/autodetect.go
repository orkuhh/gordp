package rdp

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"time"

	"github.com/orkuhh/gordp/protocol/mcs"
)

// NetMetrics holds the latest network characteristics reported by the server
// via MS-RDPBCGR 2.2.14.1.4 auto-detect messages.
type NetMetrics struct {
	BaseRTT       time.Duration
	RTT           time.Duration
	BandwidthKbps uint32
	HasBaseRTT    bool
	HasRTT        bool
	HasBandwidth  bool
}

// NetMetrics returns the latest auto-detected RTT and bandwidth metrics
// reported by the server.
func (c *Client) NetMetrics() NetMetrics {
	c.mu.RLock()
	m := c.netMetrics
	c.mu.RUnlock()
	return m
}

// Network auto-detection (MS-RDPBCGR 2.2.14): the client says it can, and
// the server measures the round trip and the bandwidth, at connect time and
// throughout the session, to pick what the session carries. The requests
// come in slow-path PDUs of the I/O channel behind a basic security header
// flagged SEC_AUTODETECT_REQ; the client answers with SEC_AUTODETECT_RSP.

const (
	// Connection types (MS-RDPBCGR 2.2.1.3.2): the local network, and one
	// for the server to detect. A round trip shorter than lanRTT is taken
	// for the local network.
	connectionTypeLAN        = 0x06
	connectionTypeAutodetect = 0x07
	lanRTT                   = 20 * time.Millisecond

	secAutodetectReq = 0x1000
	secAutodetectRsp = 0x2000

	typeIDAutodetectRequest  = 0x00
	typeIDAutodetectResponse = 0x01

	// Request types: the round trip, the bandwidth measurement's start,
	// payload and stop, connect-time and continuous, and the network
	// characteristics the server worked out.
	rttRequestConnect   = 0x1001
	rttRequest          = 0x0001
	bwStartConnect      = 0x1014
	bwStartConnectUDP   = 0x0114
	bwStart             = 0x0014
	bwPayload           = 0x0002
	bwStopConnect       = 0x002b
	bwStop              = 0x0429
	bwStopUDP           = 0x0629
	netCharResult       = 0x0840
	netCharResultBW     = 0x0880
	netCharResultAll    = 0x08c0
	rttResponse         = 0x0000
	bwResultsConnect    = 0x0003
	bwResultsContinuous = 0x000b
)

// autodetect is the state of the bandwidth measurement under way.
type autodetect struct {
	start   time.Time
	bytes   int64
	payload int64
}

// bytesConsumed returns how many wire bytes have been read past the bufio.Reader,
// excluding bytes merely pre-buffered ahead of the current PDU.
func (c *Client) bytesConsumed() int64 {
	n := c.bytesIn.Load()
	c.connMu.RLock()
	br := c.buffReader
	c.connMu.RUnlock()
	if br != nil {
		n -= int64(br.Buffered())
	}
	if n < 0 {
		return 0
	}
	return n
}

// countingReader counts what the client reads from the server, which the
// bandwidth measurement reports.
type countingReader struct {
	r io.Reader
	n *atomic.Int64
}

func (c countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.n.Add(int64(n))
	}
	return n, err
}

// newReader is the buffered reader of the connection, counting.
func (c *Client) newReader() *bufio.Reader {
	c.connMu.RLock()
	conn := c.conn
	c.connMu.RUnlock()
	return c.newReaderFor(conn)
}

func (c *Client) newReaderFor(conn net.Conn) *bufio.Reader {
	return bufio.NewReaderSize(countingReader{conn, &c.bytesIn}, readBufferSize)
}

// isAutodetect reports whether a slow-path PDU of the I/O channel is an
// auto-detect request: a basic security header flagged SEC_AUTODETECT_REQ,
// whose high flags are zero, where a share control header would have a PDU
// type.
func isAutodetect(pdu []byte) bool {
	return len(pdu) >= 8 && binary.LittleEndian.Uint16(pdu)&secAutodetectReq != 0 &&
		binary.LittleEndian.Uint16(pdu[2:]) == 0 && pdu[5] == typeIDAutodetectRequest
}

func (c *Client) autodetectOrBytes(data []byte) (io.Reader, bool, error) {
	if isAutodetect(data) {
		return nil, true, c.handleAutodetect(data[4:])
	}
	var err error
	if data, err = c.decompressData(data); err != nil {
		return nil, false, err
	}
	return bytes.NewReader(data), false, nil
}

// autodetectOr reads a slow-path PDU of the I/O channel: an auto-detect
// request it answers, reporting true, or the PDU, decompressed, to read as
// usual. Every slow-path PDU comes through here, so that the compression
// history has them all.
func (c *Client) autodetectOr(wire io.Reader) (io.Reader, bool, error) {
	var (
		data []byte
		err  error
	)
	if b, ok := wire.(*bytes.Buffer); ok {
		data = b.Bytes()
		b.Reset()
	} else {
		data, err = io.ReadAll(wire)
		if err != nil {
			return nil, false, err
		}
	}
	return c.autodetectOrBytes(data)
}

// handleAutodetect answers an auto-detect request (AUTODETECT_REQUEST_PDU,
// after the security header).
func (c *Client) handleAutodetect(req []byte) error {
	le := binary.LittleEndian
	if len(req) < 6 {
		return nil
	}
	seq, typ := le.Uint16(req[2:]), le.Uint16(req[4:])
	switch typ {
	case rttRequestConnect, rttRequest:
		return c.sendAutodetect(seq, rttResponse, nil)
	case bwStartConnect, bwStartConnectUDP, bwStart:
		c.ad = autodetect{start: time.Now(), bytes: c.bytesConsumed()}
	case bwPayload:
		// Count explicit connect-time bandwidth payload bytes as well as wire bytes.
		if len(req) >= 8 {
			pl := int64(le.Uint16(req[6:]))
			if avail := int64(len(req) - 8); pl > avail {
				pl = avail
			}
			c.ad.payload += pl
		}
	case bwStopConnect, bwStop, bwStopUDP:
		if c.ad.start.IsZero() {
			return nil
		}
		if typ == bwStopConnect && len(req) >= 8 {
			pl := int64(le.Uint16(req[6:]))
			if avail := int64(len(req) - 8); pl > avail {
				pl = avail
			}
			c.ad.payload += pl
		}
		ms := time.Since(c.ad.start).Milliseconds()
		n := c.bytesConsumed() - c.ad.bytes
		if n < c.ad.payload {
			n = c.ad.payload
		}
		if n < 0 {
			n = 0
		}
		c.ad = autodetect{}
		var resp [8]byte
		le.PutUint32(resp[0:4], uint32(max(ms, 1))) // #nosec G115 -- milliseconds of a measurement
		le.PutUint32(resp[4:8], uint32(n))          // #nosec G115 -- bytes of a measurement
		kind := uint16(bwResultsContinuous)
		if typ == bwStopConnect {
			kind = bwResultsConnect
		}
		return c.sendAutodetect(seq, kind, resp[:])
	case netCharResult, netCharResultBW, netCharResultAll:
		var (
			updated bool
			next    NetMetrics
		)
		switch typ {
		case netCharResult:
			if len(req) >= 14 {
				next.BaseRTT = time.Duration(le.Uint32(req[6:10])) * time.Millisecond
				next.RTT = time.Duration(le.Uint32(req[10:14])) * time.Millisecond
				next.HasBaseRTT = true
				next.HasRTT = true
				updated = true
			}
		case netCharResultBW:
			if len(req) >= 14 {
				next.BandwidthKbps = le.Uint32(req[6:10])
				next.RTT = time.Duration(le.Uint32(req[10:14])) * time.Millisecond
				next.HasBandwidth = true
				next.HasRTT = true
				updated = true
			}
		case netCharResultAll:
			if len(req) >= 18 {
				next.BaseRTT = time.Duration(le.Uint32(req[6:10])) * time.Millisecond
				next.BandwidthKbps = le.Uint32(req[10:14])
				next.RTT = time.Duration(le.Uint32(req[14:18])) * time.Millisecond
				next.HasBaseRTT = true
				next.HasBandwidth = true
				next.HasRTT = true
				updated = true
			}
		}
		if updated {
			c.mu.Lock()
			if next.HasBaseRTT {
				c.netMetrics.BaseRTT = next.BaseRTT
				c.netMetrics.HasBaseRTT = true
			}
			if next.HasBandwidth {
				c.netMetrics.BandwidthKbps = next.BandwidthKbps
				c.netMetrics.HasBandwidth = true
			}
			if next.HasRTT {
				c.netMetrics.RTT = next.RTT
				c.netMetrics.HasRTT = true
			}
			snapshot := c.netMetrics
			cb := c.onNetMetrics
			c.mu.Unlock()
			c.logInfo("Auto-detect: network characteristics, base RTT %v, bandwidth %d kbit/s, RTT %v",
				snapshot.BaseRTT, snapshot.BandwidthKbps, snapshot.RTT)
			if cb != nil {
				cb(snapshot)
			}
		}
	}
	return nil
}

// sendAutodetect sends an auto-detect response (AUTODETECT_RESPONSE_PDU).
func (c *Client) sendAutodetect(seq, typ uint16, body []byte) error {
	le := binary.LittleEndian
	if len(body) > 22 {
		return fmt.Errorf("autodetect response body too large: %d bytes", len(body))
	}
	c.mu.RLock()
	userID := c.userID
	globalCh := c.channelIDMap["global"]
	c.mu.RUnlock()

	if len(body) <= 8 {
		if mp, ok := c.mcsLayer.(*mcs.Protocol); ok {
			var fixed [18]byte
			le.PutUint16(fixed[0:2], secAutodetectRsp)
			le.PutUint16(fixed[2:4], 0)
			fixed[4] = byte(6 + len(body)) // #nosec G115 -- <= 14
			fixed[5] = typeIDAutodetectResponse
			le.PutUint16(fixed[6:8], seq)
			le.PutUint16(fixed[8:10], typ)
			n := 10 + copy(fixed[10:], body)
			return mp.SendFixed(userID, globalCh, fixed, n)
		}
	}
	return c.sendAutodetectFallback(userID, globalCh, seq, typ, body)
}

//go:noinline
func (c *Client) sendAutodetectFallback(userID, globalCh, seq, typ uint16, body []byte) error {
	le := binary.LittleEndian
	var buf [32]byte
	le.PutUint16(buf[0:2], secAutodetectRsp)
	le.PutUint16(buf[2:4], 0)
	buf[4] = byte(6 + len(body)) // #nosec G115 -- checked by caller (<= 28)
	buf[5] = typeIDAutodetectResponse
	le.PutUint16(buf[6:8], seq)
	le.PutUint16(buf[8:10], typ)
	n := 10 + copy(buf[10:], body)
	return c.mcsLayer.Send(userID, globalCh, buf[:n])
}
