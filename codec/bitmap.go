// Package codec implements RDP bitmap decompression algorithms including
// interleaved RLE, planar, and NSCodec as specified in MS-RDPBCGR and MS-RDPNSC.
package codec

import (
	"encoding/binary"
	"sync"
)

// FlipVertical flips bitmap data vertically (in-place).
// RDP sends bitmaps bottom-up, this flips them to top-down.
func FlipVertical(data []byte, width, height, bytesPerPixel int) {
	if width <= 0 || height <= 1 || bytesPerPixel <= 0 {
		return
	}

	rowDelta64 := uint64(width) * uint64(bytesPerPixel)
	if rowDelta64 == 0 || rowDelta64 > uint64(len(data))/uint64(height) {
		return
	}
	rowDelta := int(rowDelta64)

	tmp := make([]byte, rowDelta)
	half := height / 2

	for i := 0; i < half; i++ {
		topLine := i * rowDelta
		bottomLine := (height - 1 - i) * rowDelta

		copy(tmp, data[topLine:topLine+rowDelta])
		copy(data[topLine:topLine+rowDelta], data[bottomLine:bottomLine+rowDelta])
		copy(data[bottomLine:bottomLine+rowDelta], tmp)
	}
}

// paletteMu protects currentPalette from concurrent access
var paletteMu sync.RWMutex

// currentPalette holds the active 256-color palette (set by server via palette update)
var currentPalette [256][4]byte // RGBA format

// SetPalette updates the current palette from server data
// RDP palette format: array of RGB entries (R, G, B - 3 bytes each)
// Thread-safe: uses mutex for concurrent access.
func SetPalette(data []byte, numColors int) {
	paletteMu.Lock()
	defer paletteMu.Unlock()

	if numColors > 256 {
		numColors = 256
	}
	for i := 0; i < numColors && i*3+2 < len(data); i++ {
		// RDP sends RGB format (3 bytes per entry)
		currentPalette[i][0] = data[i*3+0] // R
		currentPalette[i][1] = data[i*3+1] // G
		currentPalette[i][2] = data[i*3+2] // B
		currentPalette[i][3] = 255         // A
	}
}

// Palette is a 256-colour palette, RGBA.
type Palette [256][4]byte

// Palette8ToRGBA converts 8-bit paletted data to 32-bit RGBA using current palette
// Thread-safe: uses mutex for concurrent access.
func Palette8ToRGBA(src []byte, dst []byte) {
	paletteMu.RLock()
	pal := Palette(currentPalette)
	paletteMu.RUnlock()
	pal.ToRGBA(src, dst)
}

// ToRGBA converts 8-bit paletted pixels to RGBA with p.
func (p *Palette) ToRGBA(src, dst []byte) {
	if p == nil {
		return
	}
	n := min(len(src), len(dst)/4)
	if n == 0 {
		return
	}
	src = src[:n]
	dst = dst[:n*4]
	i := 0
	for ; i+3 < n; i += 4 {
		sb := src[i : i+4 : i+4]
		db := dst[i*4 : i*4+16 : i*4+16]
		p0 := uint64(binary.LittleEndian.Uint32(p[sb[0]][:]))
		p1 := uint64(binary.LittleEndian.Uint32(p[sb[1]][:]))
		p2 := uint64(binary.LittleEndian.Uint32(p[sb[2]][:]))
		p3 := uint64(binary.LittleEndian.Uint32(p[sb[3]][:]))
		binary.LittleEndian.PutUint64(db[0:], p0|p1<<32)
		binary.LittleEndian.PutUint64(db[8:], p2|p3<<32)
	}
	for ; i < n; i++ {
		binary.LittleEndian.PutUint32(dst[i*4:], binary.LittleEndian.Uint32(p[src[i]][:]))
	}
}

// init initializes the palette with default Windows system colors
func init() {
	// Initialize with default Windows system palette
	for i := 0; i < 256; i++ {
		currentPalette[i][0] = defaultPalette[i][0]
		currentPalette[i][1] = defaultPalette[i][1]
		currentPalette[i][2] = defaultPalette[i][2]
		currentPalette[i][3] = 255
	}
}

// DefaultPalette is the Windows default system palette, which a session
// has until the server sends its own.
func DefaultPalette() Palette {
	var p Palette
	for i, c := range defaultPalette {
		p[i] = [4]byte{c[0], c[1], c[2], 255}
	}
	return p
}

// defaultPalette is the Windows default 256-color system palette
var defaultPalette = [256][3]byte{
	// First 10: Windows system colors
	{0x00, 0x00, 0x00}, // 0: Black
	{0x80, 0x00, 0x00}, // 1: Dark Red
	{0x00, 0x80, 0x00}, // 2: Dark Green
	{0x80, 0x80, 0x00}, // 3: Dark Yellow
	{0x00, 0x00, 0x80}, // 4: Dark Blue
	{0x80, 0x00, 0x80}, // 5: Dark Magenta
	{0x00, 0x80, 0x80}, // 6: Dark Cyan
	{0xC0, 0xC0, 0xC0}, // 7: Light Gray
	{0xC0, 0xDC, 0xC0}, // 8: Money Green
	{0xA6, 0xCA, 0xF0}, // 9: Sky Blue
	// 10-225: Color cube (6x6x6 = 216 colors)
	{0x00, 0x00, 0x00}, {0x00, 0x00, 0x33}, {0x00, 0x00, 0x66}, {0x00, 0x00, 0x99}, {0x00, 0x00, 0xCC}, {0x00, 0x00, 0xFF},
	{0x00, 0x33, 0x00}, {0x00, 0x33, 0x33}, {0x00, 0x33, 0x66}, {0x00, 0x33, 0x99}, {0x00, 0x33, 0xCC}, {0x00, 0x33, 0xFF},
	{0x00, 0x66, 0x00}, {0x00, 0x66, 0x33}, {0x00, 0x66, 0x66}, {0x00, 0x66, 0x99}, {0x00, 0x66, 0xCC}, {0x00, 0x66, 0xFF},
	{0x00, 0x99, 0x00}, {0x00, 0x99, 0x33}, {0x00, 0x99, 0x66}, {0x00, 0x99, 0x99}, {0x00, 0x99, 0xCC}, {0x00, 0x99, 0xFF},
	{0x00, 0xCC, 0x00}, {0x00, 0xCC, 0x33}, {0x00, 0xCC, 0x66}, {0x00, 0xCC, 0x99}, {0x00, 0xCC, 0xCC}, {0x00, 0xCC, 0xFF},
	{0x00, 0xFF, 0x00}, {0x00, 0xFF, 0x33}, {0x00, 0xFF, 0x66}, {0x00, 0xFF, 0x99}, {0x00, 0xFF, 0xCC}, {0x00, 0xFF, 0xFF},
	{0x33, 0x00, 0x00}, {0x33, 0x00, 0x33}, {0x33, 0x00, 0x66}, {0x33, 0x00, 0x99}, {0x33, 0x00, 0xCC}, {0x33, 0x00, 0xFF},
	{0x33, 0x33, 0x00}, {0x33, 0x33, 0x33}, {0x33, 0x33, 0x66}, {0x33, 0x33, 0x99}, {0x33, 0x33, 0xCC}, {0x33, 0x33, 0xFF},
	{0x33, 0x66, 0x00}, {0x33, 0x66, 0x33}, {0x33, 0x66, 0x66}, {0x33, 0x66, 0x99}, {0x33, 0x66, 0xCC}, {0x33, 0x66, 0xFF},
	{0x33, 0x99, 0x00}, {0x33, 0x99, 0x33}, {0x33, 0x99, 0x66}, {0x33, 0x99, 0x99}, {0x33, 0x99, 0xCC}, {0x33, 0x99, 0xFF},
	{0x33, 0xCC, 0x00}, {0x33, 0xCC, 0x33}, {0x33, 0xCC, 0x66}, {0x33, 0xCC, 0x99}, {0x33, 0xCC, 0xCC}, {0x33, 0xCC, 0xFF},
	{0x33, 0xFF, 0x00}, {0x33, 0xFF, 0x33}, {0x33, 0xFF, 0x66}, {0x33, 0xFF, 0x99}, {0x33, 0xFF, 0xCC}, {0x33, 0xFF, 0xFF},
	{0x66, 0x00, 0x00}, {0x66, 0x00, 0x33}, {0x66, 0x00, 0x66}, {0x66, 0x00, 0x99}, {0x66, 0x00, 0xCC}, {0x66, 0x00, 0xFF},
	{0x66, 0x33, 0x00}, {0x66, 0x33, 0x33}, {0x66, 0x33, 0x66}, {0x66, 0x33, 0x99}, {0x66, 0x33, 0xCC}, {0x66, 0x33, 0xFF},
	{0x66, 0x66, 0x00}, {0x66, 0x66, 0x33}, {0x66, 0x66, 0x66}, {0x66, 0x66, 0x99}, {0x66, 0x66, 0xCC}, {0x66, 0x66, 0xFF},
	{0x66, 0x99, 0x00}, {0x66, 0x99, 0x33}, {0x66, 0x99, 0x66}, {0x66, 0x99, 0x99}, {0x66, 0x99, 0xCC}, {0x66, 0x99, 0xFF},
	{0x66, 0xCC, 0x00}, {0x66, 0xCC, 0x33}, {0x66, 0xCC, 0x66}, {0x66, 0xCC, 0x99}, {0x66, 0xCC, 0xCC}, {0x66, 0xCC, 0xFF},
	{0x66, 0xFF, 0x00}, {0x66, 0xFF, 0x33}, {0x66, 0xFF, 0x66}, {0x66, 0xFF, 0x99}, {0x66, 0xFF, 0xCC}, {0x66, 0xFF, 0xFF},
	{0x99, 0x00, 0x00}, {0x99, 0x00, 0x33}, {0x99, 0x00, 0x66}, {0x99, 0x00, 0x99}, {0x99, 0x00, 0xCC}, {0x99, 0x00, 0xFF},
	{0x99, 0x33, 0x00}, {0x99, 0x33, 0x33}, {0x99, 0x33, 0x66}, {0x99, 0x33, 0x99}, {0x99, 0x33, 0xCC}, {0x99, 0x33, 0xFF},
	{0x99, 0x66, 0x00}, {0x99, 0x66, 0x33}, {0x99, 0x66, 0x66}, {0x99, 0x66, 0x99}, {0x99, 0x66, 0xCC}, {0x99, 0x66, 0xFF},
	{0x99, 0x99, 0x00}, {0x99, 0x99, 0x33}, {0x99, 0x99, 0x66}, {0x99, 0x99, 0x99}, {0x99, 0x99, 0xCC}, {0x99, 0x99, 0xFF},
	{0x99, 0xCC, 0x00}, {0x99, 0xCC, 0x33}, {0x99, 0xCC, 0x66}, {0x99, 0xCC, 0x99}, {0x99, 0xCC, 0xCC}, {0x99, 0xCC, 0xFF},
	{0x99, 0xFF, 0x00}, {0x99, 0xFF, 0x33}, {0x99, 0xFF, 0x66}, {0x99, 0xFF, 0x99}, {0x99, 0xFF, 0xCC}, {0x99, 0xFF, 0xFF},
	{0xCC, 0x00, 0x00}, {0xCC, 0x00, 0x33}, {0xCC, 0x00, 0x66}, {0xCC, 0x00, 0x99}, {0xCC, 0x00, 0xCC}, {0xCC, 0x00, 0xFF},
	{0xCC, 0x33, 0x00}, {0xCC, 0x33, 0x33}, {0xCC, 0x33, 0x66}, {0xCC, 0x33, 0x99}, {0xCC, 0x33, 0xCC}, {0xCC, 0x33, 0xFF},
	{0xCC, 0x66, 0x00}, {0xCC, 0x66, 0x33}, {0xCC, 0x66, 0x66}, {0xCC, 0x66, 0x99}, {0xCC, 0x66, 0xCC}, {0xCC, 0x66, 0xFF},
	{0xCC, 0x99, 0x00}, {0xCC, 0x99, 0x33}, {0xCC, 0x99, 0x66}, {0xCC, 0x99, 0x99}, {0xCC, 0x99, 0xCC}, {0xCC, 0x99, 0xFF},
	{0xCC, 0xCC, 0x00}, {0xCC, 0xCC, 0x33}, {0xCC, 0xCC, 0x66}, {0xCC, 0xCC, 0x99}, {0xCC, 0xCC, 0xCC}, {0xCC, 0xCC, 0xFF},
	{0xCC, 0xFF, 0x00}, {0xCC, 0xFF, 0x33}, {0xCC, 0xFF, 0x66}, {0xCC, 0xFF, 0x99}, {0xCC, 0xFF, 0xCC}, {0xCC, 0xFF, 0xFF},
	{0xFF, 0x00, 0x00}, {0xFF, 0x00, 0x33}, {0xFF, 0x00, 0x66}, {0xFF, 0x00, 0x99}, {0xFF, 0x00, 0xCC}, {0xFF, 0x00, 0xFF},
	{0xFF, 0x33, 0x00}, {0xFF, 0x33, 0x33}, {0xFF, 0x33, 0x66}, {0xFF, 0x33, 0x99}, {0xFF, 0x33, 0xCC}, {0xFF, 0x33, 0xFF},
	{0xFF, 0x66, 0x00}, {0xFF, 0x66, 0x33}, {0xFF, 0x66, 0x66}, {0xFF, 0x66, 0x99}, {0xFF, 0x66, 0xCC}, {0xFF, 0x66, 0xFF},
	{0xFF, 0x99, 0x00}, {0xFF, 0x99, 0x33}, {0xFF, 0x99, 0x66}, {0xFF, 0x99, 0x99}, {0xFF, 0x99, 0xCC}, {0xFF, 0x99, 0xFF},
	{0xFF, 0xCC, 0x00}, {0xFF, 0xCC, 0x33}, {0xFF, 0xCC, 0x66}, {0xFF, 0xCC, 0x99}, {0xFF, 0xCC, 0xCC}, {0xFF, 0xCC, 0xFF},
	{0xFF, 0xFF, 0x00}, {0xFF, 0xFF, 0x33}, {0xFF, 0xFF, 0x66}, {0xFF, 0xFF, 0x99}, {0xFF, 0xFF, 0xCC}, {0xFF, 0xFF, 0xFF},
	// 226-245: Grayscale ramp
	{0x08, 0x08, 0x08}, {0x12, 0x12, 0x12}, {0x1C, 0x1C, 0x1C}, {0x26, 0x26, 0x26},
	{0x30, 0x30, 0x30}, {0x3A, 0x3A, 0x3A}, {0x44, 0x44, 0x44}, {0x4E, 0x4E, 0x4E},
	{0x58, 0x58, 0x58}, {0x62, 0x62, 0x62}, {0x6C, 0x6C, 0x6C}, {0x76, 0x76, 0x76},
	{0x80, 0x80, 0x80}, {0x8A, 0x8A, 0x8A}, {0x94, 0x94, 0x94}, {0x9E, 0x9E, 0x9E},
	{0xA8, 0xA8, 0xA8}, {0xB2, 0xB2, 0xB2}, {0xBC, 0xBC, 0xBC}, {0xE6, 0xE6, 0xE6},
	// 246-255: Windows system colors (end)
	{0xFF, 0xFB, 0xF0}, // 246: Cream
	{0xA0, 0xA0, 0xA4}, // 247: Medium Gray
	{0x80, 0x80, 0x80}, // 248: Dark Gray
	{0xFF, 0x00, 0x00}, // 249: Red
	{0x00, 0xFF, 0x00}, // 250: Green
	{0xFF, 0xFF, 0x00}, // 251: Yellow
	{0x00, 0x00, 0xFF}, // 252: Blue
	{0xFF, 0x00, 0xFF}, // 253: Magenta
	{0x00, 0xFF, 0xFF}, // 254: Cyan
	{0xFF, 0xFF, 0xFF}, // 255: White
}

// RGB555ToRGBA converts 15-bit RGB555 to 32-bit RGBA
func RGB555ToRGBA(src []byte, dst []byte) {
	n := min(len(src)/2, len(dst)/4)
	if n == 0 {
		return
	}
	src = src[:n*2]
	dst = dst[:n*4]
	i := 0
	if useSIMD && n >= 16 {
		n16 := n >> 4
		rgb555ToRGBASIMD(&src[0], &dst[0], n16)
		i = n16 << 4
	}
	for ; i+3 < n; i += 4 {
		sb := src[i*2 : i*2+8 : i*2+8]
		db := dst[i*4 : i*4+16 : i*4+16]
		v := binary.LittleEndian.Uint64(sb)
		p0 := rgb555Pixel(uint16(v))
		p1 := rgb555Pixel(uint16(v >> 16))
		p2 := rgb555Pixel(uint16(v >> 32))
		p3 := rgb555Pixel(uint16(v >> 48))
		binary.LittleEndian.PutUint64(db[0:], uint64(p0)|uint64(p1)<<32)
		binary.LittleEndian.PutUint64(db[8:], uint64(p2)|uint64(p3)<<32)
	}
	for ; i < n; i++ {
		pel := binary.LittleEndian.Uint16(src[i*2:])
		binary.LittleEndian.PutUint32(dst[i*4:], rgb555Pixel(pel))
	}
}

func rgb555Pixel(pel uint16) uint32 {
	p := uint32(pel)
	r := ((p >> 7) & 0x0000F8) | ((p >> 12) & 0x000007)
	g := ((p << 6) & 0x00F800) | ((p << 1) & 0x000700)
	b := ((p << 19) & 0xF80000) | ((p << 14) & 0x070000)
	return r | g | b | 0xFF000000
}

var rgb565LUT [65536]uint32

func init() {
	for pel := 0; pel < 65536; pel++ {
		r := ((pel & 0xF800) >> 11)
		g := ((pel & 0x07E0) >> 5)
		b := (pel & 0x001F)
		r = (r << 3) | (r >> 2)
		g = (g << 2) | (g >> 4)
		b = (b << 3) | (b >> 2)
		rgb565LUT[pel] = uint32(r) | uint32(g)<<8 | uint32(b)<<16 | 0xFF000000
	}
}

// RGB565ToRGBA converts 16-bit RGB565 to 32-bit RGBA
func RGB565ToRGBA(src []byte, dst []byte) {
	n := min(len(src)/2, len(dst)/4)
	if n == 0 {
		return
	}
	src = src[:n*2]
	dst = dst[:n*4]
	i := 0
	if useSIMD && n >= 16 {
		n16 := n >> 4
		rgb565ToRGBASIMD(&src[0], &dst[0], n16)
		i = n16 << 4
	}
	for ; i+3 < n; i += 4 {
		sb := src[i*2 : i*2+8 : i*2+8]
		db := dst[i*4 : i*4+16 : i*4+16]
		v := binary.LittleEndian.Uint64(sb)
		p0 := rgb565LUT[uint16(v)]
		p1 := rgb565LUT[uint16(v>>16)]
		p2 := rgb565LUT[uint16(v>>32)]
		p3 := rgb565LUT[uint16(v>>48)]
		binary.LittleEndian.PutUint64(db[0:], uint64(p0)|uint64(p1)<<32)
		binary.LittleEndian.PutUint64(db[8:], uint64(p2)|uint64(p3)<<32)
	}
	for ; i < n; i++ {
		s := i * 2
		binary.LittleEndian.PutUint32(dst[i*4:], rgb565LUT[uint16(src[s])|uint16(src[s+1])<<8])
	}
}

// BGR24ToRGBA converts 24-bit BGR to 32-bit RGBA
func BGR24ToRGBA(src []byte, dst []byte) {
	n := min(len(src)/3, len(dst)/4)
	if n == 0 {
		return
	}
	src = src[:n*3]
	dst = dst[:n*4]
	i := 0
	if useSIMD && n >= 6 {
		// Each 4-pixel SIMD group may read 16 bytes advancing by 12, so cap at (n-2)/4
		// to keep the final 16-byte load strictly within len(src) == n*3.
		n4 := (n - 2) >> 2
		bgr24ToRGBASIMD(&src[0], &dst[0], n4)
		i = n4 << 2
	}
	for ; i+3 < n; i += 4 {
		s := i * 3
		d := i * 4
		sb := src[s : s+12 : s+12]
		db := dst[d : d+16 : d+16]
		p0 := uint32(sb[2]) | uint32(sb[1])<<8 | uint32(sb[0])<<16 | 0xFF000000
		p1 := uint32(sb[5]) | uint32(sb[4])<<8 | uint32(sb[3])<<16 | 0xFF000000
		p2 := uint32(sb[8]) | uint32(sb[7])<<8 | uint32(sb[6])<<16 | 0xFF000000
		p3 := uint32(sb[11]) | uint32(sb[10])<<8 | uint32(sb[9])<<16 | 0xFF000000
		binary.LittleEndian.PutUint64(db[0:], uint64(p0)|uint64(p1)<<32)
		binary.LittleEndian.PutUint64(db[8:], uint64(p2)|uint64(p3)<<32)
	}
	for ; i < n; i++ {
		s := i * 3
		d := i * 4
		sb := src[s : s+3 : s+3]
		binary.LittleEndian.PutUint32(dst[d:], uint32(sb[2])|uint32(sb[1])<<8|uint32(sb[0])<<16|0xFF000000)
	}
}

// BGRA32ToRGBA converts 32-bit BGRA to 32-bit RGBA
func BGRA32ToRGBA(src []byte, dst []byte) {
	npix := min(len(src)/4, len(dst)/4)
	if npix == 0 {
		return
	}
	n := npix * 4
	src = src[:n]
	dst = dst[:n]
	i := 0
	if useSIMD && npix >= 8 {
		n8 := npix >> 3
		bgra32ToRGBASIMD(&src[0], &dst[0], n8)
		i = n8 << 5
	}
	for ; i+8 <= n; i += 8 {
		v := binary.LittleEndian.Uint64(src[i:])
		out := ((v & 0x000000FF000000FF) << 16) |
			(v & 0x0000FF000000FF00) |
			((v >> 16) & 0x000000FF000000FF) |
			0xFF000000FF000000
		binary.LittleEndian.PutUint64(dst[i:], out)
	}
	if i < n {
		v := binary.LittleEndian.Uint32(src[i:])
		binary.LittleEndian.PutUint32(dst[i:], ((v&0xFF)<<16)|(v&0xFF00)|((v>>16)&0xFF)|0xFF000000)
	}
}

// ProcessBitmap handles decompression, flip, and color conversion in one call.
// Returns the RGBA output buffer on success, nil on failure.
// The noHdr flag indicates NO_BITMAP_COMPRESSION_HDR was set — for 32bpp compressed,
// this means RDP6 Planar codec; without it, 32bpp uses 24-bit interleaved RLE.
func ProcessBitmap(src []byte, width, height, bpp int, isCompressed bool, rowDelta int, noHdr bool) []byte {
	paletteMu.RLock()
	pal := Palette(currentPalette)
	paletteMu.RUnlock()
	return ProcessBitmapPalette(src, width, height, bpp, isCompressed, rowDelta, noHdr, &pal)
}

const maxPooledBufferCap = 16 << 20

var bitmapRawPool = sync.Pool{
	New: func() any { return &[]byte{} },
}

func putPooledBuf(pool *sync.Pool, p *[]byte) {
	if cap(*p) <= maxPooledBufferCap {
		pool.Put(p)
	}
}

// ProcessBitmapPalette is ProcessBitmap with 8-bit bitmaps in pal's colours,
// a session's own, where ProcessBitmap takes the palette SetPalette last
// set for the whole process.
func ProcessBitmapPalette(src []byte, width, height, bpp int, isCompressed bool, rowDelta int, noHdr bool, pal *Palette) []byte {
	if width <= 0 || height <= 0 || width > 8192 || height > 8192 {
		return nil
	}
	rgba := make([]byte, width*height*4)
	if !ProcessBitmapInto(rgba, width*4, src, width, height, bpp, isCompressed, rowDelta, noHdr, pal) {
		return nil
	}
	return rgba
}

// ProcessBitmapInto handles decompression, vertical flip, and color conversion
// directly into dst (top-down RGBA, 4 bytes per pixel, stride dstStride bytes).
func ProcessBitmapInto(dst []byte, dstStride int, src []byte, width, height, bpp int, isCompressed bool, rowDelta int, noHdr bool, pal *Palette) bool {
	if width <= 0 || height <= 0 || width > 8192 || height > 8192 {
		return false
	}
	if dstStride < width*4 || uint64(len(dst)) < uint64(height-1)*uint64(dstStride)+uint64(width)*4 {
		return false
	}

	// For 32-bit compressed with NO_BITMAP_COMPRESSION_HDR (RDP6), try Planar codec
	if isCompressed && bpp == 32 && noHdr && len(src) > 0 {
		formatHeader := src[0]
		// Planar: reserved bits 7-6 must be zero
		// planar data that doesn't decode is corrupt: drawn as
		// interleaved RLE, it would be garbage.
		if formatHeader&0xC0 == 0 {
			return DecodePlanarInto(dst, dstStride, src, width, height, true) == nil
		}
	}

	var raw []byte
	var rawBytesPerPixel int
	switch bpp {
	case 8:
		rawBytesPerPixel = 1
	case 15, 16:
		rawBytesPerPixel = 2
	case 24:
		rawBytesPerPixel = 3
	case 32:
		if isCompressed {
			// MS-RDPBCGR: RLE only supports up to 24-bit (3 bytes per pixel);
			// 32-bit color depth uses 24-bit encoding in compressed stream.
			rawBytesPerPixel = 3
		} else {
			rawBytesPerPixel = 4
		}
	default:
		return false
	}

	rawSize := width * height * rawBytesPerPixel
	var rawPtr *[]byte
	if isCompressed {
		rawPtr = bitmapRawPool.Get().(*[]byte)
		if cap(*rawPtr) < rawSize {
			*rawPtr = make([]byte, rawSize)
		} else {
			*rawPtr = (*rawPtr)[:rawSize]
		}
		raw = *rawPtr
		defer putPooledBuf(&bitmapRawPool, rawPtr)
		var written int
		var ok bool
		switch bpp {
		case 8:
			written, ok = rleDecodeTo(src, raw, width, 1, 0xFF)
		case 15:
			written, ok = rleDecodeTo(src, raw, width*2, 2, 0x7FFF)
		case 16:
			written, ok = rleDecodeTo(src, raw, width*2, 2, 0xFFFF)
		case 24, 32:
			written, ok = rleDecodeTo(src, raw, width*3, 3, 0xFFFFFF)
		}
		if !ok {
			return false
		}
		if written < len(raw) {
			clear(raw[written:])
		}
	} else if len(src) >= rawSize {
		raw = src
	} else {
		rawPtr = bitmapRawPool.Get().(*[]byte)
		if cap(*rawPtr) < rawSize {
			*rawPtr = make([]byte, rawSize)
		} else {
			*rawPtr = (*rawPtr)[:rawSize]
		}
		raw = *rawPtr
		defer putPooledBuf(&bitmapRawPool, rawPtr)
		copy(raw, src)
		clear(raw[len(src):])
	}

	// RDP sends bitmaps bottom-up; write rows top-down directly to avoid an
	// intermediate buffer flip pass.
	srcStride := width * rawBytesPerPixel
	rowBytes := width * 4
	switch bpp {
	case 8:
		for y := 0; y < height; y++ {
			srcRow := raw[y*srcStride : (y+1)*srcStride]
			dstOff := (height - 1 - y) * dstStride
			pal.ToRGBA(srcRow, dst[dstOff:dstOff+rowBytes])
		}
	case 15:
		for y := 0; y < height; y++ {
			srcRow := raw[y*srcStride : (y+1)*srcStride]
			dstOff := (height - 1 - y) * dstStride
			RGB555ToRGBA(srcRow, dst[dstOff:dstOff+rowBytes])
		}
	case 16:
		for y := 0; y < height; y++ {
			srcRow := raw[y*srcStride : (y+1)*srcStride]
			dstOff := (height - 1 - y) * dstStride
			RGB565ToRGBA(srcRow, dst[dstOff:dstOff+rowBytes])
		}
	case 24, 32:
		if rawBytesPerPixel == 4 {
			for y := 0; y < height; y++ {
				srcRow := raw[y*srcStride : (y+1)*srcStride]
				dstOff := (height - 1 - y) * dstStride
				BGRA32ToRGBA(srcRow, dst[dstOff:dstOff+rowBytes])
			}
		} else {
			for y := 0; y < height; y++ {
				srcRow := raw[y*srcStride : (y+1)*srcStride]
				dstOff := (height - 1 - y) * dstStride
				BGR24ToRGBA(srcRow, dst[dstOff:dstOff+rowBytes])
			}
		}
	}

	return true
}
