package imagecodec

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestDecodeIcon(t *testing.T) {
	le := binary.LittleEndian
	ico := func(side byte, frame []byte) []byte {
		header := make([]byte, 22)
		header[2], header[4], header[6], header[7] = 1, 1, side, side
		le.PutUint32(header[14:], uint32(len(frame)))
		le.PutUint32(header[18:], 22)
		return append(header, frame...)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	if img := DecodeIcon(ico(32, buf.Bytes())); img == nil || img.Bounds().Dx() != 32 {
		t.Fatal("PNG frame")
	}
	dib := make([]byte, 40+16+8)
	dib[0], dib[4], dib[8], dib[12], dib[14] = 40, 2, 4, 1, 32
	dib[50], dib[51] = 255, 255
	data := ico(2, dib)
	img := DecodeIcon(data)
	if img == nil || color.NRGBAModel.Convert(img.At(0, 0)) != (color.NRGBA{R: 255, A: 255}) {
		t.Fatal("bottom-up BGRA frame")
	}
	dib[51], dib[60] = 0, 0x80
	img = DecodeIcon(ico(2, dib))
	if img == nil {
		t.Fatal("mask frame")
	}
	_, _, _, a := img.At(0, 0).RGBA()
	_, _, _, b := img.At(1, 0).RGBA()
	if a != 0 || b != 65535 {
		t.Fatal("incorrect mask", a, b)
	}
	for i := range data {
		if DecodeIcon(data[:i]) != nil {
			t.Fatalf("accepted truncated icon %d", i)
		}
	}
	le.PutUint32(data[18:], 0xffffffff)
	if DecodeIcon(data) != nil || DecodeIcon(ico(16, buf.Bytes())) != nil {
		t.Fatal("accepted invalid directory")
	}
}
