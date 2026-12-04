package clipboard

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestDIBGrayPreviewOrientationAndBound(t *testing.T) {
	for _, top := range []bool{false, true} {
		dib := make([]byte, 56)
		binary.LittleEndian.PutUint32(dib, 40)
		binary.LittleEndian.PutUint32(dib[4:], 2)
		height := int32(2)
		if top {
			height = -height
		}
		binary.LittleEndian.PutUint32(dib[8:], uint32(height))
		binary.LittleEndian.PutUint16(dib[12:], 1)
		binary.LittleEndian.PutUint16(dib[14:], 32)
		white := []byte{255, 255, 255, 255, 255, 255, 255, 255}
		black := make([]byte, 8)
		if top {
			copy(dib[40:], white)
			copy(dib[48:], black)
		} else {
			copy(dib[40:], black)
			copy(dib[48:], white)
		}
		img, scaled, err := DIBGrayPreview(bytes.NewReader(dib), int64(len(dib)), 1)
		if err != nil || !scaled || len(img.Pix) != 1 || img.Pix[0] != 255 {
			t.Fatalf("top=%v gray=%v scaled=%v err=%v", top, img, scaled, err)
		}
	}
}
