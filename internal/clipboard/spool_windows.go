package clipboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"image/png"
	"io"
	"os"
	"time"
)

// Snapshot the already locked OS clipboard directly to a buffered file. The
// kernel copies the existing clipboard pages; Go never creates a second
// screenshot-sized allocation. Hashing/thumbnail work happens after closing the
// clipboard, and the queue holds only file paths. Interrupted/unpersisted jobs
// own their file and delete it when evicted.
func spoolClipboardImage() captureReadResult {
	h, _, err := procGetClipboardData.Call(CF_DIB)
	if h == 0 {
		return captureReadFailure(SkipReasonReadFailed, "image data", err, true)
	}
	size, _, err := procGlobalSize.Call(h)
	if size == 0 {
		return captureReadFailure(SkipReasonReadFailed, "image size", err, true)
	}
	if size > 50*1024*1024 {
		return captureReadResult{reason: SkipReasonOversizedImage}
	}
	ptr, _, err := procGlobalLock.Call(h)
	if ptr == 0 {
		return captureReadFailure(SkipReasonReadFailed, "image lock", err, true)
	}
	defer procGlobalUnlock.Call(h)
	if imageDir == "" {
		return captureReadFailure(SkipReasonReadFailed, "image directory", nil, false)
	}
	file, err := os.CreateTemp(imageDir, "capture-*.dib")
	if err != nil {
		return captureReadFailure(SkipReasonReadFailed, "image file", err, false)
	}
	_, writeErr := file.Write(byteSliceFromPointer(ptr, int(size)))
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(file.Name())
		if writeErr == nil {
			writeErr = closeErr
		}
		return captureReadFailure(SkipReasonReadFailed, "image file", writeErr, false)
	}
	return captureReadResult{entry: &ClipEntry{Type: "image", Content: file.Name(), Preview: "[图片]", Timestamp: time.Now().UnixMilli(), pendingImage: true}}
}

func finishSpooledImage(entry *ClipEntry) error {
	file, err := os.Open(entry.Content)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() > 50*1024*1024 {
		return fmt.Errorf("invalid image size")
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return err
	}
	entry.ContentHash = hex.EncodeToString(hash.Sum(nil))
	preview, err := DIBPreview(file, info.Size(), 160)
	if err == nil {
		var encoded bytes.Buffer
		encoder := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := encoder.Encode(&encoded, preview); err == nil {
			entry.Thumbnail = "data:image/png;base64," + base64.StdEncoding.EncodeToString(encoded.Bytes())
		}
	}
	return nil
}
