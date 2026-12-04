package storage

import (
	"context"
	"database/sql"
	"strings"

	"clipbox/internal/clipboard"
)

// GetNativeDetail bounds text materialized for passive preview. Copy/export
// still fetch the original by ID. One extra character lets the view say when
// the preview was shortened without allocating a multi-megabyte text value.
func (s *Store) GetNativeDetail(ctx context.Context, id int64) (*clipboard.ClipEntry, error) {
	// Legacy images may contain megabytes of base64; their saved thumbnail
	// suffices for preview. File paths fit well within the Windows path limit.
	columns := strings.Replace(clipColumns, "content,", "CASE WHEN type = 'text' THEN substr(content, 1, 20001) WHEN length(content) <= 32768 THEN content ELSE '' END AS content,", 1)
	var e clipboard.ClipEntry
	err := s.db.QueryRowContext(ctx, "SELECT "+columns+" FROM clips WHERE id = ?", id).Scan(
		&e.ID, &e.Type, &e.Content, &e.Preview, &e.Thumbnail, &e.Timestamp, &e.Pinned,
		&e.SourceApp, &e.SourceTitle, &e.SourcePath, &e.Note, &e.Tags)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (s *Store) ReleaseIdleMemory(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "PRAGMA shrink_memory")
	return err
}

// NativePage reads just one screenful and one look-ahead row. Searching never
// waits for an exact total, and a newer keystroke can cancel the SQL operation.
func (s *Store) NativePage(ctx context.Context, query, kind, tag string, offset int) ([]clipboard.ClipEntry, bool, error) {
	const pageSize = 50
	clipType := normalizeClipType(kind)
	where, args := searchWhere(query, clipType)
	if strings.TrimSpace(query) == "" {
		where, args = "", nil
		if clipType != "all" {
			where, args = "WHERE type = ?", []interface{}{clipType}
		}
	}
	where, args = appendTagWhere(where, args, normalizeTagFilter(tag))
	if kind == "pinned" {
		if where == "" {
			where = "WHERE pinned = 1"
		} else {
			where += " AND pinned = 1"
		}
	}
	columns, from := clipListColumns, "clips"
	if s.shouldUseFTS(query) {
		if fts, values, ok := ftsWhere(query, clipType, tag); ok {
			where, args = "WHERE "+fts, values
			columns, from = qualifiedClipColumns("c"), "clips c JOIN clips_fts ON clips_fts.rowid = c.id"
			if kind == "pinned" {
				where += " AND c.pinned = 1"
			}
		}
	}
	if offset < 0 {
		offset = 0
	}
	order := "pinned DESC, timestamp DESC, id DESC"
	if from != "clips" {
		order = "c.pinned DESC, c.timestamp DESC, c.id DESC"
	}
	args = append(args, pageSize+1, offset)
	rows, err := s.db.QueryContext(ctx, "SELECT "+columns+" FROM "+from+" "+where+" ORDER BY "+order+" LIMIT ? OFFSET ?", args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	items, err := scanClipRows(rows)
	if err != nil {
		return nil, false, err
	}
	more := len(items) > pageSize
	if more {
		items = items[:pageSize]
	}
	return items, more, nil
}
