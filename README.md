# gordp

[![Go Reference](https://pkg.go.dev/badge/github.com/orkuhh/gordp.svg)](https://pkg.go.dev/github.com/orkuhh/gordp)
[![Go Version](https://img.shields.io/badge/Go-1.27.3%2B-00ADD8?logo=go)](https://go.dev/)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

An embeddable, zero-CGo Remote Desktop Protocol (RDP) client library for Go.

`gordp` handles connection negotiation, CredSSP/NLA authentication, licensing, session management, virtual channels, bulk decompression, and AVX2-accelerated codec decoding. Your application supplies the network dialer and owns the framebuffer, windowing, input capture, and audio playback.

Forked from [rcarmo/go-rdp](https://github.com/rcarmo/go-rdp) and reworked into a standalone Go library focused on direct embedding, the MS-RDPEGFX graphics pipeline, high-throughput decoding, and modern Windows / RDS / xrdp compatibility.

[Features](#features) · [Differences from `rcarmo/go-rdp`](#differences-from-rcarmogo-rdp) · [Installation](#installation) · [Quick Start](#quick-start) · [Integration Guide](#integration-guide) · [Packages](#packages) · [Performance & SIMD](#performance--simd) · [Development](#development)

---

## Features

- **Session & Protocol** — RDP 5+ over TLS 1.2+, CredSSP/NLA (NTLMv2 with CredSSP v2–v6 binding), full MS-RDPELE licensing exchange (Windows RDS hosts and xrdp), network auto-detection (MS-RDPBCGR 2.2.14 RTT and bandwidth measurement), automatic session reactivation on resize, and disconnect reason reporting (`LastErrorInfo`).
- **Graphics Pipeline (`MS-RDPEGFX`)** — Dynamic virtual channel (`Microsoft::Windows::RDS::Graphics`) with built-in RDP 8.0 ZGFX decompression and optional `sync.Pool`-backed buffer ownership (`GraphicsHandler.PoolData` / `PutGraphicsBuf`) for zero steady-state allocations across async decode pipelines.
- **Codecs & Bulk Decompression** — Interleaved RLE, Planar, NSCodec, RemoteFX (`MS-RDPRFX`), ClearCodec (`MS-RDPEGFX`), RemoteFX Progressive (`MS-RDPEGFX`), ZGFX, and MPPC (RDP 4.0/5.0 bulk compression for fast-path, slow-path, and virtual channels).
- **AVX2 Acceleration** — Hand-tuned `amd64` AVX2 assembly kernels for color conversion, planar decoding, RemoteFX DWT/YCbCr, and Progressive DWT passes, with runtime CPU feature detection and automatic pure-Go fallback (`-tags purego`).
- **Virtual Channels & Session Controls** — Dynamic display resizing (`MS-RDPEDISP` over `DRDYNVC`), RDPSND audio redirection with PCM volume helpers, custom static virtual channels (`AddChannel` / `SendChannel`), output suppression (`SuppressOutput`), refresh requests (`RefreshRect` / `RefreshRectSize`), HiDPI scaling (`SetScale`), keyboard layout (`SetKeyboardLayout`), performance flags (`SetPerformanceFlags`), and console/admin sessions (`SetConsoleSession`).
- **Embeddable Transport & Minimal Dependencies** — Caller-supplied `DialContext` for direct TCP, proxies, or custom tunnels; custom peer certificate verification (`SetCertificateCheck`) for TOFU/fingerprint pinning; zero CGo; single runtime dependency (`golang.org/x/sys` for CPU feature detection).

---

## Differences from `rcarmo/go-rdp`

Both libraries share the core RDP connection flow, caller-supplied dialing, NLA, RDPSND audio, dynamic resizing, and base bitmap/NSCodec/RemoteFX decoding. `orkuhh/gordp` diverges from upstream [`rcarmo/go-rdp`](https://github.com/rcarmo/go-rdp) (compared against [`5b081fe`](https://github.com/rcarmo/go-rdp/tree/5b081feb69ef89d1baae663a28f0d8d8156c4156)) in the following areas:

| Area | `rcarmo/go-rdp` | `orkuhh/gordp` |
| --- | --- | --- |
| **Packaging & footprint** | Full application (web client, server, WASM frontend) with embeddable wrapper in `pkg/rdp`; depends on `pion/dtls` and `golang.org/x/net`. | Standalone Go library (`github.com/orkuhh/gordp/rdp`, `codec/...`, `auth`, `protocol/...`); only `golang.org/x/sys` at runtime. |
| **Graphics pipeline (`MS-RDPEGFX`)** | Not exposed. | Full `DRDYNVC` graphics channel via [`GraphicsHandler`](rdp/graphics.go), ZGFX decompression, and pooled buffer handoff (`PoolData` / `PutGraphicsBuf`). |
| **Codecs & compression** | Interleaved RLE, Planar, NSCodec, RemoteFX. | Adds [`codec/clear`](codec/clear) (ClearCodec), [`codec/progressive`](codec/progressive) (RemoteFX Progressive), [`codec/zgfx`](codec/zgfx) (RDP 8.0 ZGFX), and [`protocol/mppc`](protocol/mppc) (RDP 4.0/5.0 bulk decompression across fast-path, slow-path, and virtual channels). |
| **SIMD acceleration** | Pure Go only. | `amd64` AVX2 assembly in `codec`, `codec/rfx`, and `codec/progressive` with automatic runtime detection and `-tags purego` fallback. |
| **Protocol completeness** | Minimal licensing check; surfaces `ErrDeactivateAll` to caller; internal virtual-channel hooks. | Full [MS-RDPELE licensing](rdp/licensing.go) handshake, [network auto-detection](rdp/autodetect.go) (RTT/bandwidth), automatic session reactivation (`Update.Reactivated` + `DesktopSize`), [`SuppressOutput`](rdp/refresh_rect.go), public `RefreshRect` / `RefreshRectSize`, and public [`AddChannel` / `SendChannel`](rdp/channels.go) with negotiated chunk sizing. |
| **TLS & NLA hardening** | Configures TLS 1.0–1.2 for CredSSP; standard TLS validation or skip-verify. | Enforces strict TLS 1.2 for CredSSP/NLA (avoiding TLS 1.0/1.1 fallback and Windows 11 Schannel TLS 1.3 CredSSP rejections), enforces TLS 1.2+ for standard RDP security, adds [`SetCertificateCheck`](rdp/options.go) for custom trust verification, and adds a 64 KiB ciphertext read buffer on TLS connections. |
| **Session options & diagnostics** | Basic connection and RFX toggles. | Adds `SetKeyboardLayout`, `SetScale`, `SetPerformanceFlags`, `SetConsoleSession`, `LastErrorInfo`, and `AudioHandler.Volume` / `ApplyPCMVolume`. |
| **Omitted upstream features** | Includes web UI/server, RemoteApp/RAIL (`RemoteApp`, `RailState`), UDP multitransport (`rdpeudp`/`rdpemt`), and a convenience `NewClient`. | Intentionally omitted to keep the library focused on full-desktop sessions over caller-managed transports via `NewClientWithDialContext`. |

---

## Installation

Requires **Go 1.27.3** or later.

```sh
go get github.com/orkuhh/gordp/rdp@latest
```

---

## Quick Start

Set `RDP_HOST` to the server's DNS hostname (matching the server certificate, without a port), along with `RDP_USER` and `RDP_PASSWORD`, then run `go run .`:

```go
package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"time"

	"github.com/orkuhh/gordp/rdp"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	host := os.Getenv("RDP_HOST")
	user := os.Getenv("RDP_USER")
	password := os.Getenv("RDP_PASSWORD")
	if host == "" || user == "" || password == "" {
		return fmt.Errorf("set RDP_HOST, RDP_USER, and RDP_PASSWORD")
	}

	dialer := net.Dialer{Timeout: 10 * time.Second}
	client, err := rdp.NewClientWithDialContext(
		context.Background(),
		dialer.DialContext,
		net.JoinHostPort(host, "3389"),
		user,
		password,
		1280,
		720,
		32,
	)
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	defer client.Close()

	// Configure security, session options, and channels before Connect.
	client.SetTLSConfig(false, host)
	client.SetUseNLA(true)

	if err := client.Connect(); err != nil {
		return fmt.Errorf("connect: %w", err)
	}

	width, height := client.DesktopSize()
	log.Printf("connected (%dx%d)", width, height)

	for {
		update, err := client.GetUpdate()
		if err != nil {
			if code := client.LastErrorInfo(); code != 0 {
				return fmt.Errorf("session ended (ERRINFO 0x%08x): %w", code, err)
			}
			return fmt.Errorf("read update: %w", err)
		}
		if update == nil {
			continue
		}
		if update.Reactivated {
			width, height = client.DesktopSize()
			log.Printf("session reactivated (%dx%d)", width, height)
			continue
		}
		log.Printf("received display update (%d bytes)", len(update.Data))
	}
}
```

### Lifecycle notes

- **Immediate dial:** `NewClientWithDialContext` dials the TCP transport immediately; the dialer's timeout covers only transport setup.
- **Pre-connect configuration:** Call option setters (`SetUseNLA`, `SetTLSConfig`, `SetCertificateCheck`, `SetScale`, `SetKeyboardLayout`, `SetPerformanceFlags`, `SetConsoleSession`, `SetEnableRFX`) and channel registrations (`EnableDisplayControl`, `EnableGraphics`, `EnableAudio`, `AddChannel`) **before** `Connect`.
- **Single receive loop:** Keep calling `GetUpdate` for the entire session. It drives incoming virtual channel, display control, audio, and graphics pipeline callbacks in addition to returning bitmap updates.
- **Buffer reuse:** `GetUpdate` reuses its internal receive buffer on subsequent calls. Copy `update.Data` before the next `GetUpdate` call if you decode updates asynchronously.

---

## Integration Guide

### Authentication & Certificates

- **NLA (CredSSP):** Opt-in via `SetUseNLA(true)`. CredSSP runs over strict TLS 1.2 to prevent TLS 1.0/1.1 fallback and remain compatible with Windows 11 Schannel.
- **System CA verification:** Enabled by default. Pass `skipValidation = false` and the expected hostname to `SetTLSConfig(false, host)`.
- **Self-signed / pinned certificates:** Use `SetCertificateCheck` to replace standard CA chain verification with application-defined trust (such as TOFU or SHA-256 fingerprint pinning). The callback runs during the TLS handshake before any credentials are sent:

```go
client.SetCertificateCheck(func(cert *x509.Certificate) error {
	sum := sha256.Sum256(cert.Raw)
	if !bytes.Equal(sum[:], expectedSHA256) {
		return fmt.Errorf("unexpected server certificate fingerprint: %x", sum)
	}
	return nil
})
```

### Client API Overview

| Capability | Client API | Application Responsibility |
| --- | --- | --- |
| **Display updates** | `GetUpdate`, `DesktopSize` | Parse FastPath/slow-path bitmap updates and composite dirty regions onto your framebuffer. Handle `update.Reactivated` by reading the new `DesktopSize()`. |
| **Graphics pipeline** | `EnableDisplayControl`, `EnableGraphics`, `SendGraphics`, `PutGraphicsBuf` | Advertise client RDPGFX capabilities on channel open, decode surface PDUs (ClearCodec, Progressive, RemoteFX, etc.), and acknowledge frames. |
| **Dynamic resize** | `EnableDisplayControl`, `RequestResize` | Send desired dimensions once the dynamic channel is active; react to `update.Reactivated`. |
| **Output control** | `SuppressOutput`, `RefreshRect`, `RefreshRectSize` | Pause updates while a viewer window is minimized or hidden and request a redraw on resume. |
| **Keyboard & mouse** | `SendInputEvents` | Encode FastPath input events and pass the event count and serialized bytes. |
| **Audio output** | `EnableAudio`, `GetAudioHandler`, `ApplyPCMVolume` | Register an `AudioCallback` on the handler and play received audio frames through your audio backend. |
| **Custom channels** | `AddChannel`, `SendChannel` | Register a static virtual channel (e.g., `cliprdr`) before `Connect` and implement its PDU framing. |
| **Session tuning** | `SetScale`, `SetKeyboardLayout`, `SetPerformanceFlags`, `SetConsoleSession`, `SetEnableRFX`, `LastErrorInfo` | Configure HiDPI scaling, Windows input locale, bandwidth/visual flags, admin console login, and disconnect diagnostics. |

### Graphics Pipeline (`MS-RDPEGFX`)

The graphics pipeline runs over `DRDYNVC`, so enable both display control and graphics **before** `Connect`:

```go
client.EnableDisplayControl()
client.EnableGraphics(rdp.GraphicsHandler{
	Opened: func() {
		// Advertise RDPGFX client capabilities once the server opens the channel.
		_ = client.SendGraphics(clientCapsAdvertisePDU)
	},
	PoolData: func(pdus []byte) {
		// Hand off ownership of the ZGFX-decompressed buffer to a worker goroutine.
		// Always return the slice to the pool once decoding completes.
		go func(buf []byte) {
			defer rdp.PutGraphicsBuf(buf)
			handleRDPGFX(buf)
		}(pdus)
	},
})
```

- Callbacks execute on the goroutine calling `GetUpdate`.
- Incoming payloads are already ZGFX-decompressed and may contain multiple concatenated RDPGFX PDUs.
- Use `Data` for synchronous processing (its backing buffer may be reused on the next receive), or use `PoolData` + `rdp.PutGraphicsBuf` for zero-allocation handoff to async decode goroutines.

---

## Packages

| Package | Description |
| --- | --- |
| [`rdp`](rdp) | High-level RDP client, connection lifecycle, TLS/NLA, licensing, auto-detect, bulk decompression, virtual channels, audio, display control, and graphics pipeline. |
| [`auth`](auth) | NTLMv2 and CredSSP (`TSRequest` v2–v6) authentication primitives. |
| [`codec`](codec) | Interleaved RLE, Planar, NSCodec, and pixel format conversion (`BGRA32`, `BGR24`, `RGB565`, `RGB555`, 8-bit palette) with `amd64` AVX2 acceleration. |
| [`codec/clear`](codec/clear) | ClearCodec lossless graphics pipeline decoder (`MS-RDPEGFX 2.2.4.1`). |
| [`codec/progressive`](codec/progressive) | RemoteFX Progressive graphics pipeline decoder (`MS-RDPEGFX 2.2.4.2`) with `amd64` AVX2 acceleration. |
| [`codec/rfx`](codec/rfx) | RemoteFX tile decoder (`MS-RDPRFX`) with `amd64` AVX2 acceleration. |
| [`codec/zgfx`](codec/zgfx) | RDP 8.0 ZGFX segmented bulk decompressor (`MS-RDPEGFX 2.2.5`). |
| [`protocol/...`](protocol) | Wire-level protocol layers: `tpkt`, `x224`, `mcs`, `gcc`, `pdu`, `fastpath`, `mppc`, `drdynvc`, `rdpedisp`, `audio`, and `encoding` (ASN.1/BER/PER). |
| [`logging`](logging) | Lightweight stderr logger controlled via `GORDP_DEBUG`. |

---

## Performance & SIMD

On `amd64`, `codec`, `codec/rfx`, and `codec/progressive` dispatch hot loops (YCoCg/YCbCr conversion, pixel swizzling, planar delta decoding, and inverse DWT) to AVX2 assembly when `golang.org/x/sys/cpu` reports AVX2 support. Other architectures and CPUs without AVX2 fall back to pure Go automatically.

To force the pure-Go implementation on `amd64` (for testing, profiling, or environments prohibiting assembly), build or test with the `purego` tag:

```sh
go test -tags purego ./...
```

---

## Development

```sh
# Inspect the client API
go doc ./rdp.Client

# Run the full test suite (native + pure-Go fallback)
go test ./...
go test -tags purego ./...

# Run codec benchmarks
go test -bench=. -benchmem ./codec/...
```

Set `GORDP_DEBUG=1` (or `GORDP_DEBUG=debug`) to enable verbose protocol debug logging on `stderr`.

---

## License

[MIT](LICENSE). Derived from [rcarmo/go-rdp](https://github.com/rcarmo/go-rdp) (MIT). ClearCodec, RemoteFX, and RemoteFX Progressive decoder implementations follow the MS-RDP specifications and FreeRDP's reference decoders.
