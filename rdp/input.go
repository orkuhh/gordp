package rdp

import "encoding/binary"

// FastPath input event codes (MS-RDPBCGR 2.2.8.1.2.2).
const (
	fpInputEventScancode uint8 = 0x00 << 5
	fpInputEventMouse    uint8 = 0x01 << 5
	fpInputEventMouseX   uint8 = 0x02 << 5
	fpInputEventSync     uint8 = 0x03 << 5
	fpInputEventUnicode  uint8 = 0x04 << 5
)

// KeyFlags describes modifier flags for FastPath keyboard scancode events
// (MS-RDPBCGR 2.2.8.1.2.2.1).
type KeyFlags uint8

const (
	// KeyRelease marks a key release (FASTPATH_INPUT_KBDFLAGS_RELEASE).
	KeyRelease KeyFlags = 0x01
	// KeyExtended marks an extended scancode prefixed with 0xE0
	// (FASTPATH_INPUT_KBDFLAGS_EXTENDED).
	KeyExtended KeyFlags = 0x02
	// KeyExtended1 marks an extended scancode prefixed with 0xE1
	// (FASTPATH_INPUT_KBDFLAGS_EXTENDED1).
	KeyExtended1 KeyFlags = 0x04
)

// MouseFlags describes button, motion, and wheel flags for FastPath pointer
// events (MS-RDPBCGR 2.2.8.1.2.2.3).
type MouseFlags uint16

const (
	// MouseWheelMask masks the 9-bit signed two's-complement wheel rotation
	// value (bits 0..8, including MouseWheelNegative at 0x0100; MS-RDPBCGR
	// 2.2.8.1.1.3.1.1.3 WheelRotationMask). For example, combining MouseWheel
	// with MouseFlags(delta)&MouseWheelMask for delta = -120 produces 0x0388
	// (scroll down).
	MouseWheelMask MouseFlags = 0x01FF
	// MouseWheelNegative indicates negative (down/left) wheel rotation
	// (PTRFLAGS_WHEEL_NEGATIVE).
	MouseWheelNegative MouseFlags = 0x0100
	// MouseWheel indicates vertical mouse wheel rotation (PTRFLAGS_WHEEL).
	MouseWheel MouseFlags = 0x0200
	// MouseHWheel indicates horizontal mouse wheel rotation (PTRFLAGS_HWHEEL).
	MouseHWheel MouseFlags = 0x0400
	// MouseMove indicates pointer movement (PTRFLAGS_MOVE).
	MouseMove MouseFlags = 0x0800
	// MouseButton1 indicates the primary/left mouse button (PTRFLAGS_BUTTON1).
	MouseButton1 MouseFlags = 0x1000
	// MouseButton2 indicates the secondary/right mouse button (PTRFLAGS_BUTTON2).
	MouseButton2 MouseFlags = 0x2000
	// MouseButton3 indicates the middle mouse button (PTRFLAGS_BUTTON3).
	MouseButton3 MouseFlags = 0x4000
	// MouseDown indicates a button press when set, or release when clear
	// (PTRFLAGS_DOWN).
	MouseDown MouseFlags = 0x8000
)

// ExtendedMouseFlags describes flags for FastPath extended pointer events
// (MS-RDPBCGR 2.2.8.1.2.2.4).
type ExtendedMouseFlags uint16

const (
	// ExtendedMouseButton1 indicates extended button 1 / X1 / back
	// (PTRXFLAGS_BUTTON1).
	ExtendedMouseButton1 ExtendedMouseFlags = 0x0001
	// ExtendedMouseButton2 indicates extended button 2 / X2 / forward
	// (PTRXFLAGS_BUTTON2).
	ExtendedMouseButton2 ExtendedMouseFlags = 0x0002
	// ExtendedMouseDown indicates a press when set, or release when clear
	// (PTRXFLAGS_DOWN).
	ExtendedMouseDown ExtendedMouseFlags = 0x8000
)

// SyncFlags describes toggle-key lock state bits for FastPath synchronize
// events (MS-RDPBCGR 2.2.8.1.2.2.2).
type SyncFlags uint8

const (
	// SyncScrollLock indicates Scroll Lock is active.
	SyncScrollLock SyncFlags = 0x01
	// SyncNumLock indicates Num Lock is active.
	SyncNumLock SyncFlags = 0x02
	// SyncCapsLock indicates Caps Lock is active.
	SyncCapsLock SyncFlags = 0x04
	// SyncKanaLock indicates Kana Lock is active.
	SyncKanaLock SyncFlags = 0x08
)

// AppendScancodeEvent appends a 2-byte TS_FP_KEYBOARD_EVENT to dst.
func AppendScancodeEvent(dst []byte, scancode uint8, flags KeyFlags) []byte {
	return append(dst, fpInputEventScancode|uint8(flags&0x1F), scancode)
}

// ScancodeEvent returns a newly allocated 2-byte TS_FP_KEYBOARD_EVENT.
func ScancodeEvent(scancode uint8, flags KeyFlags) []byte {
	return AppendScancodeEvent(make([]byte, 0, 2), scancode, flags)
}

// AppendUnicodeEvent appends a 3-byte TS_FP_UNICODE_KEYBOARD_EVENT to dst.
func AppendUnicodeEvent(dst []byte, codePoint uint16, release bool) []byte {
	hdr := fpInputEventUnicode
	if release {
		hdr |= uint8(KeyRelease)
	}
	dst = append(dst, hdr)
	return binary.LittleEndian.AppendUint16(dst, codePoint)
}

// UnicodeEvent returns a newly allocated 3-byte TS_FP_UNICODE_KEYBOARD_EVENT.
func UnicodeEvent(codePoint uint16, release bool) []byte {
	return AppendUnicodeEvent(make([]byte, 0, 3), codePoint, release)
}

// AppendMouseEvent appends a 7-byte TS_FP_POINTER_EVENT to dst.
func AppendMouseEvent(dst []byte, flags MouseFlags, x, y uint16) []byte {
	dst = append(dst, fpInputEventMouse)
	dst = binary.LittleEndian.AppendUint16(dst, uint16(flags))
	dst = binary.LittleEndian.AppendUint16(dst, x)
	return binary.LittleEndian.AppendUint16(dst, y)
}

// MouseEvent returns a newly allocated 7-byte TS_FP_POINTER_EVENT.
func MouseEvent(flags MouseFlags, x, y uint16) []byte {
	return AppendMouseEvent(make([]byte, 0, 7), flags, x, y)
}

// AppendExtendedMouseEvent appends a 7-byte TS_FP_POINTERX_EVENT to dst.
func AppendExtendedMouseEvent(dst []byte, flags ExtendedMouseFlags, x, y uint16) []byte {
	dst = append(dst, fpInputEventMouseX)
	dst = binary.LittleEndian.AppendUint16(dst, uint16(flags))
	dst = binary.LittleEndian.AppendUint16(dst, x)
	return binary.LittleEndian.AppendUint16(dst, y)
}

// ExtendedMouseEvent returns a newly allocated 7-byte TS_FP_POINTERX_EVENT.
func ExtendedMouseEvent(flags ExtendedMouseFlags, x, y uint16) []byte {
	return AppendExtendedMouseEvent(make([]byte, 0, 7), flags, x, y)
}

// AppendSyncEvent appends a 1-byte TS_FP_SYNC_EVENT to dst.
func AppendSyncEvent(dst []byte, flags SyncFlags) []byte {
	return append(dst, fpInputEventSync|uint8(flags&0x0F))
}

// SyncEvent returns a newly allocated 1-byte TS_FP_SYNC_EVENT.
func SyncEvent(flags SyncFlags) []byte {
	return AppendSyncEvent(make([]byte, 0, 1), flags)
}

// SendScancode sends a single FastPath keyboard scancode event with zero heap
// allocations.
func (c *Client) SendScancode(scancode uint8, flags KeyFlags) error {
	var buf [2]byte
	return c.SendInputEvents(1, AppendScancodeEvent(buf[:0], scancode, flags))
}

// SendUnicode sends a single FastPath Unicode keyboard event with zero heap
// allocations.
func (c *Client) SendUnicode(codePoint uint16, release bool) error {
	var buf [3]byte
	return c.SendInputEvents(1, AppendUnicodeEvent(buf[:0], codePoint, release))
}

// SendMouse sends a single FastPath pointer event with zero heap allocations.
func (c *Client) SendMouse(flags MouseFlags, x, y uint16) error {
	var buf [7]byte
	return c.SendInputEvents(1, AppendMouseEvent(buf[:0], flags, x, y))
}

// SendExtendedMouse sends a single FastPath extended pointer event with zero
// heap allocations.
func (c *Client) SendExtendedMouse(flags ExtendedMouseFlags, x, y uint16) error {
	var buf [7]byte
	return c.SendInputEvents(1, AppendExtendedMouseEvent(buf[:0], flags, x, y))
}

// SendSync sends a single FastPath keyboard lock synchronization event with
// zero heap allocations.
func (c *Client) SendSync(flags SyncFlags) error {
	var buf [1]byte
	return c.SendInputEvents(1, AppendSyncEvent(buf[:0], flags))
}
