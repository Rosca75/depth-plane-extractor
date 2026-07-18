// imageio.go — image decoding, EXIF orientation, and the working-copy resize.
//
// This file implements pipeline stage 1 (CLAUDE.md §3): decode the source
// file, rotate/flip it according to its EXIF orientation tag (phone JPEGs are
// often stored sideways, CLAUDE.md §7.6), and produce a downscaled "working
// copy" (≤ 2048 px longest edge) that every interactive stage operates on.
//
// No third-party EXIF library is used: we only need one tag (orientation,
// 0x0112), so we parse just enough of the JPEG APP1 segment by hand.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	// image/jpeg is imported normally (not blank) because recompressJPEG
	// encodes/decodes in memory; importing it also registers the decoder for
	// image.Decode. image/png is decode-registration only.
	"image/jpeg"
	_ "image/png"
	"os"

	// x/image/draw provides high-quality scalers (CatmullRom = bicubic-like).
	// Aliased to xdraw so it does not collide with the stdlib image/draw.
	xdraw "golang.org/x/image/draw"
)

// maxWorkingEdge is the longest edge of the working copy (CLAUDE.md §3,
// stage 1). Depth inference and all preview work happen at this size; only
// export goes back to the original resolution.
const maxWorkingEdge = 2048

// loadImageFile decodes a JPEG or PNG from disk, applies its EXIF orientation
// (JPEG only — PNG has no EXIF orientation in practice) and returns the
// upright full-resolution image as *image.RGBA.
func loadImageFile(path string) (*image.RGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("cannot open image: %w", err)
	}
	defer f.Close()

	decoded, format, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("cannot decode image (JPG and PNG are supported): %w", err)
	}

	// Convert whatever subformat the decoder produced (YCbCr, paletted, …)
	// into plain RGBA so the rest of the pipeline has one pixel layout.
	rgba := toRGBA(decoded)

	// EXIF orientation only matters for JPEGs (that's where cameras write it).
	if format == "jpeg" {
		orientation := readJPEGOrientation(path) // 1 on any failure = "already upright"
		rgba = applyOrientation(rgba, orientation)
	}
	return rgba, nil
}

// toRGBA copies any image.Image into a fresh *image.RGBA with origin (0,0).
// If the input already is an RGBA anchored at the origin it is returned as-is.
func toRGBA(src image.Image) *image.RGBA {
	if r, ok := src.(*image.RGBA); ok && r.Bounds().Min == (image.Point{}) {
		return r
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	// draw.Src copies pixels 1:1 (no alpha blending against the destination).
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

// recompressJPEG implements the "reduce quality" load option (item 0): the
// image is JPEG-encoded at the requested quality and decoded again, all in
// memory. The source FILE is never rewritten (§7.1) — only the in-memory copy
// the pipeline works on loses the fine detail, which shrinks every later
// export and clipboard encode.
func recompressJPEG(img *image.RGBA, quality int) (*image.RGBA, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, fmt.Errorf("in-memory recompress failed: %w", err)
	}
	decoded, err := jpeg.Decode(&buf)
	if err != nil {
		return nil, fmt.Errorf("in-memory recompress decode failed: %w", err)
	}
	return toRGBA(decoded), nil
}

// resizeRGBA implements the "reduce dimensions" load option (item 0): both
// edges are scaled by pct/100 with the same CatmullRom kernel used everywhere
// else in the pipeline.
func resizeRGBA(img *image.RGBA, pct int) *image.RGBA {
	w := img.Bounds().Dx() * pct / 100
	h := img.Bounds().Dy() * pct / 100
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), xdraw.Src, nil)
	return dst
}

// makeWorkingCopy downscales an image so its longest edge is at most
// maxWorkingEdge pixels, using CatmullRom (a bicubic-class kernel — the same
// quality level the validation notebook used). Images already small enough
// are returned unchanged: upscaling would only invent detail.
func makeWorkingCopy(src *image.RGBA) *image.RGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	longest := w
	if h > longest {
		longest = h
	}
	if longest <= maxWorkingEdge {
		return src
	}
	// Scale both edges by the same factor so the aspect ratio is preserved.
	scale := float64(maxWorkingEdge) / float64(longest)
	nw := int(float64(w)*scale + 0.5)
	nh := int(float64(h)*scale + 0.5)
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
	return dst
}

// ---------------------------------------------------------------------------
// EXIF orientation — minimal JPEG APP1 parser
// ---------------------------------------------------------------------------

// readJPEGOrientation extracts the EXIF orientation tag (0x0112) from a JPEG
// file. It returns a value in 1..8 (see applyOrientation for the meaning) and
// falls back to 1 ("normal, no transform needed") on ANY parse problem —
// a photo we cannot parse is displayed as stored, never rejected.
//
// JPEG layout recap: the file is a sequence of segments, each starting with a
// 0xFF marker byte + a type byte + a big-endian 16-bit length (which includes
// the length field itself). EXIF metadata lives in an APP1 (0xFFE1) segment
// whose payload starts with the ASCII header "Exif\0\0" followed by a TIFF
// structure that contains the actual tags.
func readJPEGOrientation(path string) int {
	data, err := os.ReadFile(path)
	if err != nil || len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1 // not a JPEG (or unreadable) — treat as upright
	}

	// Walk the segment chain starting right after the SOI (0xFFD8) marker.
	offset := 2
	for offset+4 <= len(data) {
		if data[offset] != 0xFF {
			return 1 // segment chain is corrupt — bail out safely
		}
		marker := data[offset+1]
		// SOS (start of scan, 0xDA) means compressed pixel data begins:
		// there is no EXIF after this point.
		if marker == 0xDA {
			return 1
		}
		segLen := int(binary.BigEndian.Uint16(data[offset+2 : offset+4]))
		if segLen < 2 || offset+2+segLen > len(data) {
			return 1 // declared length runs past the file — corrupt
		}
		if marker == 0xE1 { // APP1 — candidate EXIF segment
			payload := data[offset+4 : offset+2+segLen]
			if o := parseExifOrientation(payload); o >= 1 && o <= 8 {
				return o
			}
			// An APP1 that is not EXIF (e.g. XMP) — keep scanning.
		}
		offset += 2 + segLen
	}
	return 1
}

// parseExifOrientation digs the orientation tag out of an APP1 payload.
// Returns 0 if the payload is not EXIF or the tag is absent.
func parseExifOrientation(p []byte) int {
	// The payload must start with the EXIF identifier "Exif\0\0".
	if len(p) < 14 || string(p[0:6]) != "Exif\x00\x00" {
		return 0
	}
	tiff := p[6:] // the TIFF structure; all offsets below are relative to it

	// TIFF header: 2 bytes byte-order ("II" = little endian, "MM" = big),
	// 2 bytes magic (42), 4 bytes offset of the first IFD (image file
	// directory — the tag table).
	var order binary.ByteOrder
	switch string(tiff[0:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 0
	}
	if order.Uint16(tiff[2:4]) != 42 {
		return 0
	}
	ifdOffset := int(order.Uint32(tiff[4:8]))
	if ifdOffset < 8 || ifdOffset+2 > len(tiff) {
		return 0
	}

	// IFD layout: 2 bytes entry count, then 12 bytes per entry:
	// tag(2) + type(2) + count(4) + value/offset(4).
	count := int(order.Uint16(tiff[ifdOffset : ifdOffset+2]))
	for i := 0; i < count; i++ {
		entry := ifdOffset + 2 + i*12
		if entry+12 > len(tiff) {
			return 0
		}
		tag := order.Uint16(tiff[entry : entry+2])
		if tag != 0x0112 { // 0x0112 = Orientation
			continue
		}
		// Orientation is a SHORT (type 3, count 1); its value is stored
		// inline in the first two bytes of the value field.
		return int(order.Uint16(tiff[entry+8 : entry+10]))
	}
	return 0
}

// applyOrientation returns a copy of img transformed so it displays upright.
// The eight EXIF orientation values describe how the STORED pixels relate to
// the scene; we apply the inverse transform:
//
//	1 = normal                      5 = transpose (flip across ↘ diagonal)
//	2 = flip horizontal             6 = rotate 90° clockwise
//	3 = rotate 180°                 7 = transverse (flip across ↗ diagonal)
//	4 = flip vertical               8 = rotate 270° clockwise
//
// Orientation 1 (and anything out of range) returns the input untouched.
func applyOrientation(img *image.RGBA, orientation int) *image.RGBA {
	if orientation <= 1 || orientation > 8 {
		return img
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()

	// Orientations 5–8 swap width and height (they involve a 90° rotation).
	dw, dh := w, h
	if orientation >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))

	// For every source pixel compute where it lands in the upright image,
	// copying the 4 RGBA bytes directly between the Pix buffers. Source rows
	// are independent, so they are split across CPU cores — on a 24 MP phone
	// photo the RGBAAt/SetRGBA version of this loop took noticeable seconds.
	parallelFor(h, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			src := img.Pix[y*img.Stride : y*img.Stride+w*4]
			for x := 0; x < w; x++ {
				var dx, dy int
				switch orientation {
				case 2: // mirrored horizontally
					dx, dy = w-1-x, y
				case 3: // rotated 180°
					dx, dy = w-1-x, h-1-y
				case 4: // mirrored vertically
					dx, dy = x, h-1-y
				case 5: // transposed
					dx, dy = y, x
				case 6: // stored rotated 90° CCW → rotate 90° CW to fix
					dx, dy = h-1-y, x
				case 7: // transversed
					dx, dy = h-1-y, w-1-x
				case 8: // stored rotated 90° CW → rotate 90° CCW to fix
					dx, dy = y, w-1-x
				}
				copy(dst.Pix[dy*dst.Stride+dx*4:dy*dst.Stride+dx*4+4], src[x*4:x*4+4])
			}
		}
	})
	return dst
}
