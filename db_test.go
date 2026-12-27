package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDBPoolsWALForeignKeysAndBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "questlog.db")
	db, err := openDB(path)
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	defer db.Close()

	var mode string
	if err := db.write.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatalf("pragma journal_mode: %v", err)
	}
	if strings.ToLower(mode) != "wal" {
		t.Fatalf("journal_mode = %q, want wal", mode)
	}
	var fk int
	if err := db.write.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, %v", fk, err)
	}
	if got := db.write.Stats().MaxOpenConnections; got != 1 {
		t.Fatalf("write pool max conns = %d, want 1", got)
	}
	if got := db.read.Stats().MaxOpenConnections; got != 4 {
		t.Fatalf("read pool max conns = %d, want 4", got)
	}

	// Read pool must reject writes.
	if _, err := db.read.Exec(`INSERT INTO users(username, password_hash, timezone, created_at) VALUES('nope', 'x', 'UTC', '2026-01-01T00:00:00Z')`); err == nil {
		t.Fatal("read pool accepted a write")
	}
	// Foreign keys enforced.
	if _, err := db.write.Exec(`INSERT INTO task_stages(task_id, title, is_done, sort_order) VALUES(99999, 'orphan', 0, 0)`); err == nil {
		t.Fatal("foreign key violation was accepted")
	}
	// Migration tracked.
	var migCount int
	if err := db.read.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE name = '0001_init.sql'`).Scan(&migCount); err != nil || migCount != 1 {
		t.Fatalf("schema_migrations 0001_init.sql count = %d, %v", migCount, err)
	}

	// Seed a row, then snapshot with VACUUM INTO.
	now := "2026-12-27T04:00:00Z"
	res, err := db.write.Exec(`INSERT INTO users(username, password_hash, timezone, is_admin, created_at) VALUES('backupuser', 'hash', 'Asia/Manila', 1, ?)`, now)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	uid, _ := res.LastInsertId()

	backup := filepath.Join(t.TempDir(), "snapshots", "backup-2026-12-27.db")
	if err := vacuumInto(db.write, backup); err != nil {
		t.Fatalf("vacuumInto: %v", err)
	}
	if info, err := os.Stat(backup); err != nil || info.Size() == 0 {
		t.Fatalf("backup file missing or empty: %v", err)
	}
	// Refuses to overwrite an existing snapshot.
	if err := vacuumInto(db.write, backup); err == nil {
		t.Fatal("vacuumInto overwrote existing backup")
	}

	snap, err := sql.Open("sqlite", "file:"+strings.ReplaceAll(backup, `\`, "/")+"?_pragma=query_only(1)")
	if err != nil {
		t.Fatalf("open snapshot: %v", err)
	}
	defer snap.Close()
	var name string
	if err := snap.QueryRow(`SELECT username FROM users WHERE id = ?`, uid).Scan(&name); err != nil || name != "backupuser" {
		t.Fatalf("snapshot user = %q, %v", name, err)
	}
	var snapMode string
	if err := snap.QueryRow(`PRAGMA journal_mode`).Scan(&snapMode); err != nil {
		t.Fatalf("snapshot pragma: %v", err)
	}
}

func TestLoginLimiterPerUserAndGlobal(t *testing.T) {
	now := time.Date(2026, 12, 27, 4, 0, 0, 0, time.UTC)
	l := newLoginLimiter(15*time.Minute, 2, 3)

	if l.blocked("alice", now) {
		t.Fatal("fresh limiter blocked")
	}
	l.fail("alice", now)
	l.fail("alice", now)
	if !l.blocked("alice", now) {
		t.Fatal("alice should be blocked after 2 failures")
	}
	if l.blocked("bob", now) {
		t.Fatal("bob should not be blocked by alice's failures")
	}
	l.reset("alice")
	if l.blocked("alice", now) {
		t.Fatal("reset should clear alice's failures")
	}
	// Global throttle trips across usernames.
	l.fail("u1", now)
	l.fail("u2", now)
	l.fail("u3", now)
	if !l.blocked("u4", now) {
		t.Fatal("global throttle should block a fresh username after 3 global failures")
	}
	// Window expiry clears buckets.
	later := now.Add(16 * time.Minute)
	if l.blocked("u4", later) || l.blocked("alice", later) {
		t.Fatal("limiter should unblock after the window passes")
	}
}

func TestBootstrapInviteCreation(t *testing.T) {
	e := newTestEnv(t)
	code, err := createInviteCode(e.db, nil, 2, 7)
	if err != nil {
		t.Fatalf("createInviteCode: %v", err)
	}
	if !inviteCodeRe.MatchString(code) {
		t.Fatalf("bad code format %q", code)
	}
	if !inviteUsable(e.db, code, utcStamp(e.clock)) {
		t.Fatal("bootstrap invite not usable")
	}
	invites, err := listInvites(e.db)
	if err != nil || len(invites) != 1 {
		t.Fatalf("listInvites = %v, %v", invites, err)
	}
	inv := invites[0]
	if inv.MaxUses != 2 || inv.UsedCount != 0 || inv.CreatedBy != nil || inv.ExpiresAt == nil {
		t.Fatalf("bootstrap invite = %+v", inv)
	}
	// days=0 means never expires.
	code2, err := createInviteCode(e.db, nil, 1, 0)
	if err != nil {
		t.Fatalf("createInviteCode no expiry: %v", err)
	}
	invites, _ = listInvites(e.db)
	found := false
	for _, ic := range invites {
		if ic.Code == code2 {
			found = true
			if ic.ExpiresAt != nil {
				t.Fatalf("days=0 invite should have no expiry: %+v", ic)
			}
		}
	}
	if !found {
		t.Fatal("no-expiry invite missing")
	}
	if _, err := createInviteCode(e.db, nil, 0, 7); err == nil {
		t.Fatal("uses=0 should fail")
	}
	if _, err := createInviteCode(e.db, nil, 1, -1); err == nil {
		t.Fatal("days=-1 should fail")
	}
}
