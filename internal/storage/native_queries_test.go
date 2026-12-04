package storage

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"clipbox/internal/clipboard"
)

func TestNativeDetailBoundsPreviewButKeepsOriginalForCopy(t *testing.T) {
	s := newTestStore(t)
	text := strings.Repeat("长文本🧪", 30000)
	id, err := s.SaveOrUpdate(clipboard.ClipEntry{Type: "text", Content: text, Preview: "长文本", Timestamp: 1})
	if err != nil {
		t.Fatal(err)
	}
	preview, err := s.GetNativeDetail(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(preview.Content) || utf8.RuneCountInString(preview.Content) != 20001 {
		t.Fatal("preview was not bounded by complete characters")
	}
	original, err := s.GetByID(id)
	if err != nil || original.Content != text {
		t.Fatal("preview changed original clipboard text")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.GetNativeDetail(ctx, id); err == nil {
		t.Fatal("canceled preview query executed")
	}
	legacy := strings.Repeat("A", 100000)
	imageID, err := s.SaveOrUpdate(clipboard.ClipEntry{Type: "image", Content: legacy, Preview: "图片", Thumbnail: "data:image/png;base64,preview", Timestamp: 2})
	if err != nil {
		t.Fatal(err)
	}
	imagePreview, err := s.GetNativeDetail(context.Background(), imageID)
	if err != nil || imagePreview.Content != "" || imagePreview.Thumbnail == "" {
		t.Fatal("legacy image preview materialized base64 or lost thumbnail")
	}
	imageOriginal, err := s.GetByID(imageID)
	if err != nil || imageOriginal.Content != legacy {
		t.Fatal("legacy image original changed")
	}
}

func TestNativePageFiltersPagingAndCancellation(t *testing.T) {
	s := newTestStore(t)
	for i := 0; i < 63; i++ {
		_, err := s.SaveOrUpdate(clipboard.ClipEntry{Type: "text", Content: fmt.Sprintf("needle 工作记录 %d", i), Preview: "preview", Timestamp: int64(i), Pinned: i == 4, Tags: "工作"})
		if err != nil {
			t.Fatal(err)
		}
	}
	first, more, err := s.NativePage(context.Background(), "", "all", "", 0)
	if err != nil || len(first) != 50 || !more || !first[0].Pinned || first[0].Content != "" {
		t.Fatalf("first page: %d, %v, %v", len(first), more, err)
	}
	next, more, err := s.NativePage(context.Background(), "", "all", "", 50)
	if err != nil || len(next) != 13 || more {
		t.Fatalf("next: %d, %v, %v", len(next), more, err)
	}
	for _, q := range []string{"needle", "工作"} {
		items, more, err := s.NativePage(context.Background(), q, "pinned", "工作", 0)
		if err != nil || len(items) != 1 || more || !items[0].Pinned {
			t.Fatalf("search %q: %d, %v", q, len(items), err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.NativePage(ctx, "needle", "all", "", 0); err == nil {
		t.Fatal("canceled query executed")
	}
}

func BenchmarkNativePage10000(b *testing.B) {
	s, err := NewStore(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	tx, err := s.db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO clips(type,content,preview,timestamp,content_hash) VALUES('text',?,?,?,?)`)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 10000; i++ {
		text := fmt.Sprintf("记录 %05d native needle", i)
		if _, err := stmt.Exec(text, text, i, fmt.Sprint(i)); err != nil {
			b.Fatal(err)
		}
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	for _, q := range []string{"", "needle", "记录", "missing"} {
		b.Run(q, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, _, err := s.NativePage(context.Background(), q, "all", "", 0); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
