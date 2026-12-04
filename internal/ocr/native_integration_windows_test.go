package ocr

import (
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

func TestNativeOCRRecognizesSyntheticText(t *testing.T) {
	if os.Getenv("CLIPBOX_TEST_OCR") != "1" {
		t.Skip("opt-in Windows OCR integration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	langs, err := Languages(ctx)
	if err != nil || len(langs) == 0 {
		t.Fatalf("languages: %v %v", langs, err)
	}
	fontBytes, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "Fonts", "arial.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := opentype.Parse(fontBytes)
	if err != nil {
		t.Fatal(err)
	}
	face, err := opentype.NewFace(parsed, &opentype.FaceOptions{Size: 42, DPI: 96, Hinting: font.HintingFull})
	if err != nil {
		t.Fatal(err)
	}
	defer face.Close()
	for _, width := range []int{1200, 4000} {
		const height = 240
		img := image.NewRGBA(image.Rect(0, 0, 1200, 240))
		draw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		d := font.Drawer{Dst: img, Src: image.Black, Face: face, Dot: fixed.P(30, 130)}
		d.DrawString("Native OCR 12345")
		dib := make([]byte, 40+width*height*4)
		binary.LittleEndian.PutUint32(dib, 40)
		binary.LittleEndian.PutUint32(dib[4:], uint32(width))
		binary.LittleEndian.PutUint32(dib[8:], uint32(height))
		binary.LittleEndian.PutUint16(dib[12:], 1)
		binary.LittleEndian.PutUint16(dib[14:], 32)
		for y := 0; y < height; y++ {
			for x := 0; x < width; x++ {
				c := color.RGBA{255, 255, 255, 255}
				if x < 1200 {
					c = img.RGBAAt(x, y)
				}
				i := 40 + ((height-1-y)*width+x)*4
				dib[i] = c.B
				dib[i+1] = c.G
				dib[i+2] = c.R
				dib[i+3] = 255
			}
		}
		path := filepath.Join(t.TempDir(), "fixture.dib")
		if err := os.WriteFile(path, dib, 0600); err != nil {
			t.Fatal(err)
		}
		result, err := RecognizeFile(ctx, path, "")
		if err != nil {
			t.Fatal(err)
		}
		got := strings.ToLower(strings.ReplaceAll(result.Text, " ", ""))
		if !strings.Contains(got, "nativeocr") || !strings.Contains(got, "12345") {
			t.Fatalf("width %d: unexpected OCR %q", width, result.Text)
		}
		t.Logf("width=%d scaled=%v recognized=%q", width, result.Scaled, result.Text)
	}
}
