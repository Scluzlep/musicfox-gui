package assets

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"errors"
	"image"
	"image/png"

	xdraw "golang.org/x/image/draw"
)

//go:embed musicfox.ico
var MusicFoxICO []byte

//go:embed musicfox.png
var MusicFoxPNG []byte

//go:embed musicfox_menubar.png
var MusicFoxMenuBarPNG []byte

// ExtractPNG256 extracts the embedded 256x256 PNG payload from assets/musicfox.ico.
func ExtractPNG256() ([]byte, error) {
	if len(MusicFoxICO) < 6 {
		return nil, errors.New("musicfox.ico too small")
	}
	count := int(binary.LittleEndian.Uint16(MusicFoxICO[4:6]))
	var fallback []byte
	for i := 0; i < count; i++ {
		off := 6 + i*16
		if off+16 > len(MusicFoxICO) {
			break
		}
		w := int(MusicFoxICO[off])
		h := int(MusicFoxICO[off+1])
		sz := int(binary.LittleEndian.Uint32(MusicFoxICO[off+8 : off+12]))
		dataOff := int(binary.LittleEndian.Uint32(MusicFoxICO[off+12 : off+16]))
		if sz <= 8 || dataOff < 0 || dataOff+sz > len(MusicFoxICO) {
			continue
		}
		chunk := MusicFoxICO[dataOff : dataOff+sz]
		if !bytes.HasPrefix(chunk, []byte("\x89PNG\r\n\x1a\n")) {
			continue
		}
		if w == 0 && h == 0 {
			return append([]byte(nil), chunk...), nil
		}
		if len(chunk) > len(fallback) {
			fallback = chunk
		}
	}
	if len(fallback) > 0 {
		return append([]byte(nil), fallback...), nil
	}
	return nil, errors.New("no PNG entry found in musicfox.ico")
}

// DecodeIconRGBA decodes the embedded app icon and scales it cleanly to size x size.
func DecodeIconRGBA(size int) (*image.RGBA, error) {
	raw := MusicFoxPNG
	if len(raw) == 0 {
		var err error
		raw, err = ExtractPNG256()
		if err != nil {
			return nil, err
		}
	}
	return decodeAndScaleRGBA(raw, size)
}

// DecodeMenuBarIconRGBA decodes the embedded monochrome transparent macOS menu bar template icon.
func DecodeMenuBarIconRGBA(size int) (*image.RGBA, error) {
	if len(MusicFoxMenuBarPNG) == 0 {
		return nil, errors.New("musicfox_menubar.png is empty")
	}
	return decodeAndScaleRGBA(MusicFoxMenuBarPNG, size)
}

func decodeAndScaleRGBA(raw []byte, size int) (*image.RGBA, error) {
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	if size <= 0 {
		size = img.Bounds().Dx()
	}
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), xdraw.Src, nil)
	return dst, nil
}
