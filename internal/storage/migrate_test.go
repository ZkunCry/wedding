package storage

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"wedding/internal/domain"
	"wedding/internal/usecase"
)

func TestUpgradeExistingDatabase(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "wedding.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err = importFiles(tx, dir); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`
		INSERT INTO staff VALUES(1,'admin','Admin');
		INSERT INTO chats VALUES(7,'{"Subscribed":true}');
		INSERT INTO replies(received,chat_id,answers) VALUES
		('2026-12-19',7,'{"name":"Иван","attendance":"Да, приду"}'),
		('2026-12-20',NULL,'{"name":"Зоя","attendance":"Да, приду"}');`); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if role, err := s.Role(1); err != nil || role != "admin" {
		t.Fatal(role, err)
	}
	if chats, err := s.Load(); err != nil || !chats[7].Subscribed {
		t.Fatal(chats, err)
	}
	if forms, err := s.CurrentGuests(); err != nil || len(forms) != 2 {
		t.Fatal(forms, err)
	}
	if r, err := s.LatestReply(7); err != nil || r == nil || r.Name != "Иван" || r.Confirmation != "" {
		t.Fatal(r, err)
	}
	now := time.Now()
	token, err := s.ReplyLink(2, now)
	if err != nil || token == "" {
		t.Fatal("missing link", err)
	}
	if ok, err := s.Claim(8, token, now.Add(24*time.Hour), usecase.Chat{}); err != nil || ok {
		t.Fatal("expired link accepted", err)
	}
}

func TestUpgradeKeepsPreviousDeclineLinks(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	links, err := db.Save(domain.Reply{Name: "Ирина", Attendance: domain.Unsure, Drinks: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.Exec("DROP INDEX reply_edit; ALTER TABLE replies DROP COLUMN edit_hash"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.UpdateWeb(links.Decline, domain.Reply{Attendance: domain.Declined, Drinks: []string{}}); err != usecase.ErrExpired {
		t.Fatal("old link gained edit rights", err)
	}
	if ok, err := db.DeclineWeb(links.Decline); err != nil || !ok {
		t.Fatal("old link stopped working", err)
	}
	guests, err := db.CurrentGuests()
	if err != nil || len(guests) != 1 || guests[0].Name != "Ирина" || guests[0].Attendance != domain.Declined {
		t.Fatal(guests, err)
	}
}
