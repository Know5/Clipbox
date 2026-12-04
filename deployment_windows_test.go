package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

// Opt-in, read-only deployment audit. Hashes logical rows without disclosing
// clipboard bodies, source titles, settings values, or encrypted credentials.
func TestDeploymentDatabaseSnapshot(t *testing.T) {
	dir, out := os.Getenv("CLIPBOX_AUDIT_DATA"), os.Getenv("CLIPBOX_AUDIT_OUTPUT")
	if dir == "" || out == "" {
		t.Skip("deployment-only read-only database audit")
	}
	uri := url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(filepath.Join(dir, "clipbox.db")), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var integrity string
	if err := db.QueryRow("PRAGMA quick_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("database check: %s, %v", integrity, err)
	}
	rows, err := db.Query(`SELECT id,type,content,preview,thumbnail,timestamp,pinned,content_hash,source_app,source_title,source_path,note,tags FROM clips ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	contentHash := sha256.New()
	encoder := json.NewEncoder(contentHash)
	counts := map[string]int{"total": 0, "text": 0, "image": 0, "pinned": 0, "missingImages": 0}
	for rows.Next() {
		var id, timestamp, pinned int64
		var kind, content, preview, thumbnail, hash, source, title, path, note, tags string
		if err := rows.Scan(&id, &kind, &content, &preview, &thumbnail, &timestamp, &pinned, &hash, &source, &title, &path, &note, &tags); err != nil {
			t.Fatal(err)
		}
		if err := encoder.Encode([]any{id, kind, content, preview, thumbnail, timestamp, pinned, hash, source, title, path, note, tags}); err != nil {
			t.Fatal(err)
		}
		counts["total"]++
		counts[kind]++
		if pinned != 0 {
			counts["pinned"]++
		}
		if kind == "image" && filepath.IsAbs(content) {
			if _, err := os.Stat(content); os.IsNotExist(err) {
				counts["missingImages"]++
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	settingsHash := sha256.New()
	encoder = json.NewEncoder(settingsHash)
	settings := 0
	rows, err = db.Query(`SELECT key,value FROM settings ORDER BY key`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			t.Fatal(err)
		}
		_ = encoder.Encode([]string{key, value})
		settings++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	snapshot := map[string]any{"integrity": integrity, "counts": counts, "historySHA256": hex.EncodeToString(contentHash.Sum(nil)), "settingsSHA256": hex.EncodeToString(settingsHash.Sum(nil)), "settingsCount": settings, "startupCommand": startupRegistryValue(), "startupBlocked": startAtLoginDisabledByOS()}
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("integrity=%s records=%d text=%d images=%d pinned=%d missingImages=%d; wrote hashes only", integrity, counts["total"], counts["text"], counts["image"], counts["pinned"], counts["missingImages"])
}
