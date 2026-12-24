package imagecodec

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
)

// DecodeIcon reads a small square frame from a website's ICO file. Prefer
// a 32px source for a 16 DIP icon and never decode an unbounded directory.
func DecodeIcon(data []byte) image.Image {
	le := binary.LittleEndian
	if len(data) < 6 || le.Uint32(data) != 0x00010000 {
		return nil
	}
	n := int(le.Uint16(data[4:]))
	if n < 1 || n > 64 || len(data) < 6+16*n {
		return nil
	}
	var best image.Image
	score := 0
	for i := range n {
		entry := data[6+16*i:]
		if entry[0] != entry[1] {
			continue
		}
		side := int(entry[0])
		if side == 0 {
			side = 256
		}
		rank := side
		if side >= 32 {
			rank = 512 - side
		}
		if rank <= score {
			continue
		}
		size, off := int(le.Uint32(entry[8:])), int(le.Uint32(entry[12:]))
		if off < 6+16*n || off > len(data) || size <= 0 || size > len(data)-off {
			continue
		}
		frame := data[off : off+size]
		var img image.Image
		if cfg, err := png.DecodeConfig(bytes.NewReader(frame)); err == nil {
			if cfg.Width != side || cfg.Height != side {
				continue
			}
			img, _ = png.Decode(bytes.NewReader(frame))
		} else {
			img = decodeIconDIB(frame, side)
		}
		if img != nil {
			best, score = img, rank
		}
	}
	return best
}

// Classic ICO stores bottom-up BGR(A) pixels and a separate one-bit mask.
// Both planes count toward the header's height, and rows align to 4 bytes.
func decodeIconDIB(data []byte, side int) image.Image {
	le := binary.LittleEndian
	if len(data) < 40 || le.Uint32(data) != 40 || int(le.Uint32(data[4:])) != side || int(le.Uint32(data[8:])) != 2*side || le.Uint16(data[12:]) != 1 || le.Uint32(data[16:]) != 0 {
		return nil
	}
	bits := int(le.Uint16(data[14:]))
	if bits != 24 && bits != 32 {
		return nil
	}
	stride := ((side*bits + 31) / 32) * 4
	maskStride := ((side + 31) / 32) * 4
	if len(data)-40 < stride*side {
		return nil
	}
	pixels := data[40 : 40+stride*side]
	mask := data[40+stride*side:]
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	hasAlpha := false
	for y := range side {
		for x := range side {
			src := pixels[(side-1-y)*stride+x*(bits/8):]
			dst := img.Pix[img.PixOffset(x, y):]
			dst[0], dst[1], dst[2] = src[2], src[1], src[0]
			if bits == 32 {
				dst[3] = src[3]
				hasAlpha = hasAlpha || src[3] != 0
			}
		}
	}
	if !hasAlpha {
		if len(mask) < maskStride*side {
			return nil
		}
		for y := range side {
			for x := range side {
				if mask[(side-1-y)*maskStride+x/8]&(0x80>>uint(x%8)) == 0 {
					img.Pix[img.PixOffset(x, y)+3] = 255
				}
			}
		}
	}
	return img
}
