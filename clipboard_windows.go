//go:build windows

// clipboard_windows.go — placing a transparent image on the Windows clipboard.
//
// Why two formats (CLAUDE.md §7.4, BUILD.md Phase 4.3)?
//
//   - The REGISTERED "PNG" format carries the raw PNG bytes, alpha and all.
//     PowerPoint (and most modern Office apps) prefer it and paste the image
//     with full transparency — this is the feature the whole app exists for.
//   - CF_DIBV5 is the fallback for applications that ignore the PNG format
//     (e.g. Paint): a 32-bit BGRA bitmap whose V5 header declares an alpha
//     channel. Apps that understand V5 alpha keep the transparency; the rest
//     at least get the pixels.
//
// Everything below is plain Win32 via golang.org/x/sys/windows — no cgo.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Win32 constants used below (values from the Windows SDK headers).
const (
	cfDIBV5      = 17         // CF_DIBV5 — 32-bit DIB with BITMAPV5HEADER
	gmemMoveable = 0x0002     // GMEM_MOVEABLE — required for clipboard memory
	biBitfields  = 3          // BI_BITFIELDS — explicit R/G/B/A channel masks
	lcsSRGB      = 0x73524742 // 'sRGB' — colour space tag for the V5 header
)

// Lazily loaded system DLLs and the functions we need from them. "Lazy" means
// the DLL is resolved on first call — these are core system libraries that
// exist on every Windows installation.
var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procOpenClipboard           = user32.NewProc("OpenClipboard")
	procCloseClipboard          = user32.NewProc("CloseClipboard")
	procEmptyClipboard          = user32.NewProc("EmptyClipboard")
	procSetClipboardData        = user32.NewProc("SetClipboardData")
	procRegisterClipboardFormat = user32.NewProc("RegisterClipboardFormatW")

	procGlobalAlloc  = kernel32.NewProc("GlobalAlloc")
	procGlobalLock   = kernel32.NewProc("GlobalLock")
	procGlobalUnlock = kernel32.NewProc("GlobalUnlock")
	procGlobalFree   = kernel32.NewProc("GlobalFree")
	// RtlMoveMemory = memcpy as a Win32 call. Used instead of a Go-side copy
	// because converting GlobalLock's raw uintptr back into a Go pointer
	// trips `go vet`'s unsafe.Pointer check (a Go GC could in theory move
	// memory between the conversion and the copy). Keeping the copy on the
	// Win32 side avoids the conversion entirely.
	procRtlMoveMemory = kernel32.NewProc("RtlMoveMemory")
)

// putBytesOnClipboard copies data into a global memory block and hands it to
// the clipboard under the given format. On success the SYSTEM owns the memory
// (we must not free it); on failure we free it ourselves.
func putBytesOnClipboard(format uintptr, data []byte) error {
	// Allocate a moveable global block — the only kind SetClipboardData accepts.
	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(len(data)))
	if hMem == 0 {
		return fmt.Errorf("GlobalAlloc failed for %d bytes", len(data))
	}
	// Lock pins the block and returns a raw pointer we can copy into.
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return fmt.Errorf("GlobalLock failed")
	}
	// Copy the bytes with RtlMoveMemory (Win32 memcpy). The
	// unsafe.Pointer→uintptr conversion of &data[0] INSIDE the Call
	// expression is the one pattern the Go runtime and `go vet` sanction
	// for syscalls; see the procRtlMoveMemory comment above.
	if len(data) > 0 {
		procRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	}
	procGlobalUnlock.Call(hMem)

	if r, _, _ := procSetClipboardData.Call(format, hMem); r == 0 {
		procGlobalFree.Call(hMem) // clipboard refused it — still ours to free
		return fmt.Errorf("SetClipboardData failed for format %d", format)
	}
	return nil
}

// buildDIBV5 serialises an NRGBA image into the CF_DIBV5 wire format:
// a 124-byte BITMAPV5HEADER followed by 32-bit BGRA pixel rows.
//
// Two conventions to know:
//   - a NEGATIVE height marks the bitmap as top-down (row 0 = top), matching
//     how the pixels are stored in Go images — no vertical flip needed;
//   - alpha is written PREMULTIPLIED (each colour channel scaled by alpha),
//     which is what Windows alpha-aware consumers (AlphaBlend & friends)
//     expect for 32-bit DIBs.
func buildDIBV5(img *image.NRGBA) []byte {
	w := img.Bounds().Dx()
	h := img.Bounds().Dy()

	var buf bytes.Buffer
	le := binary.LittleEndian
	put32 := func(v uint32) { _ = binary.Write(&buf, le, v) }
	put32s := func(v int32) { _ = binary.Write(&buf, le, v) }
	put16 := func(v uint16) { _ = binary.Write(&buf, le, v) }

	// --- BITMAPV5HEADER (124 bytes) ---------------------------------------
	put32(124)               // bV5Size: size of this header
	put32s(int32(w))         // bV5Width
	put32s(int32(-h))        // bV5Height: negative = top-down rows
	put16(1)                 // bV5Planes: always 1
	put16(32)                // bV5BitCount: 32 bits per pixel (BGRA)
	put32(biBitfields)       // bV5Compression: masks below define channels
	put32(uint32(w * h * 4)) // bV5SizeImage
	put32s(2835)             // bV5XPelsPerMeter (96 DPI, cosmetic)
	put32s(2835)             // bV5YPelsPerMeter
	put32(0)                 // bV5ClrUsed
	put32(0)                 // bV5ClrImportant
	put32(0x00FF0000)        // bV5RedMask
	put32(0x0000FF00)        // bV5GreenMask
	put32(0x000000FF)        // bV5BlueMask
	put32(0xFF000000)        // bV5AlphaMask — this is what preserves transparency
	put32(lcsSRGB)           // bV5CSType: sRGB, no embedded profile
	for i := 0; i < 9; i++ { // bV5Endpoints: CIEXYZTRIPLE, unused for sRGB
		put32(0)
	}
	put32(0) // bV5GammaRed   (unused for sRGB)
	put32(0) // bV5GammaGreen
	put32(0) // bV5GammaBlue
	put32(4) // bV5Intent: LCS_GM_IMAGES (perceptual)
	put32(0) // bV5ProfileData
	put32(0) // bV5ProfileSize
	put32(0) // bV5Reserved

	// --- Pixel data: BGRA, premultiplied, top-down ---------------------------
	// Written into a preallocated slice with direct Pix access: a full-res
	// copy is ~100 MB of pixel data, and per-byte Buffer writes plus NRGBAAt
	// calls made this the slowest part of the whole clipboard path.
	header := buf.Bytes()
	out := make([]byte, len(header)+w*h*4)
	copy(out, header)
	pixels := out[len(header):]
	parallelFor(h, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			src := img.Pix[y*img.Stride : y*img.Stride+w*4]
			dst := pixels[y*w*4 : (y+1)*w*4]
			for x := 0; x < w; x++ {
				o := x * 4
				a := uint32(src[o+3])
				// Premultiply with rounding: channel × alpha / 255.
				dst[o] = byte((uint32(src[o+2])*a + 127) / 255)   // B
				dst[o+1] = byte((uint32(src[o+1])*a + 127) / 255) // G
				dst[o+2] = byte((uint32(src[o])*a + 127) / 255)   // R
				dst[o+3] = byte(a)
			}
		}
	})
	return out
}

// copyPNGToClipboard places the image on the clipboard twice: once as raw PNG
// bytes under the registered "PNG" format, once as a CF_DIBV5 bitmap.
func copyPNGToClipboard(pngBytes []byte, img *image.NRGBA) error {
	// Register (or look up) the "PNG" clipboard format. Registration is
	// idempotent: every app asking for "PNG" gets the same format ID.
	pngName, err := windows.UTF16PtrFromString("PNG")
	if err != nil {
		return err
	}
	pngFormat, _, _ := procRegisterClipboardFormat.Call(uintptr(unsafe.Pointer(pngName)))
	if pngFormat == 0 {
		return fmt.Errorf("RegisterClipboardFormat(PNG) failed")
	}

	// Open the clipboard (0 = no owning window) and always close it again —
	// a clipboard left open blocks every other application on the system.
	//
	// OpenClipboard fails whenever ANY other process holds the clipboard at
	// that instant — clipboard managers, Office's clipboard listener and
	// remote-desktop tools grab it constantly and briefly. The standard cure
	// (item 5) is a short retry loop with backoff instead of failing on the
	// first attempt.
	opened := false
	for attempt, delay := 0, 20*time.Millisecond; attempt < 6; attempt, delay = attempt+1, delay*2 {
		if r, _, _ := procOpenClipboard.Call(0); r != 0 {
			opened = true
			break
		}
		time.Sleep(delay) // 20, 40, 80, 160, 320 ms — ~0.6 s worst case
	}
	if !opened {
		return fmt.Errorf("cannot open the clipboard — another application is holding it; close clipboard managers and try again")
	}
	defer procCloseClipboard.Call()

	// EmptyClipboard clears previous content and claims ownership.
	if r, _, _ := procEmptyClipboard.Call(); r == 0 {
		return fmt.Errorf("EmptyClipboard failed")
	}

	// Primary format: PNG with alpha — what PowerPoint pastes transparently.
	if err := putBytesOnClipboard(pngFormat, pngBytes); err != nil {
		return err
	}
	// Fallback format: CF_DIBV5 for apps that ignore "PNG".
	return putBytesOnClipboard(cfDIBV5, buildDIBV5(img))
}
