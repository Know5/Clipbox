package clipboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSpooledImageThumbnailHashAndEviction(t *testing.T) {
	dir := t.TempDir()
	dib := make([]byte, 40+16)
	binary.LittleEndian.PutUint32(dib, 40)
	binary.LittleEndian.PutUint32(dib[4:], 2)
	binary.LittleEndian.PutUint32(dib[8:], 2)
	binary.LittleEndian.PutUint16(dib[12:], 1)
	binary.LittleEndian.PutUint16(dib[14:], 32)
	copy(dib[40:], bytes.Repeat([]byte{20, 80, 160, 255}, 4))
	path := filepath.Join(dir, "capture-test.dib")
	if err := os.WriteFile(path, dib, 0600); err != nil {
		t.Fatal(err)
	}
	entry := &ClipEntry{Type: "image", Content: path, pendingImage: true}
	if err := finishSpooledImage(entry); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(dib)
	if entry.ContentHash != hex.EncodeToString(hash[:]) || entry.Thumbnail == "" {
		t.Fatalf("invalid finalized entry: %+v", entry)
	}
	w := &Watcher{jobs: make(chan clipboardJob, 1)}
	w.enqueueJob(clipboardJob{entry: entry})
	w.enqueueJob(clipboardJob{entry: &ClipEntry{Type: "text", Content: "next"}})
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("evicted image was not reclaimed")
	}
}

func TestSpooled4KImageAllocationIsBounded(t *testing.T) {
	const width, height = 3840, 2160
	file, err := os.Create(filepath.Join(t.TempDir(), "capture-4k.dib"))
	if err != nil {
		t.Fatal(err)
	}
	header := make([]byte, 40)
	binary.LittleEndian.PutUint32(header, 40)
	binary.LittleEndian.PutUint32(header[4:], width)
	binary.LittleEndian.PutUint32(header[8:], height)
	binary.LittleEndian.PutUint16(header[12:], 1)
	binary.LittleEndian.PutUint16(header[14:], 32)
	if _, err := file.Write(header); err != nil {
		t.Fatal(err)
	}
	row := bytes.Repeat([]byte{20, 80, 160, 255}, width)
	for i := 0; i < height; i++ {
		if _, err := file.Write(row); err != nil {
			t.Fatal(err)
		}
	}
	file.Close()
	entry := &ClipEntry{Type: "image", Content: file.Name(), pendingImage: true}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if err := finishSpooledImage(entry); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	allocated := after.TotalAlloc - before.TotalAlloc
	if allocated > 2*1024*1024 {
		t.Fatalf("4K processing allocated %d bytes; want <= 2 MiB", allocated)
	}
	if entry.Thumbnail == "" || entry.ContentHash == "" {
		t.Fatal("missing capture metadata")
	}
	t.Logf("4K file processing allocated %.2f MiB (not process working set)", float64(allocated)/(1024*1024))
}
