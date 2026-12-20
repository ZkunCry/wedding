package storage

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"wedding/internal/domain"
	"wedding/internal/usecase"
)

func initialize(db *sql.DB, dir string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == 0 {
		if err := importFiles(tx, dir); err != nil {
			return err
		}
		version = 1
	}
	if version == 1 {
		_, err = tx.Exec(`
 ALTER TABLE replies ADD COLUMN asked INTEGER NOT NULL DEFAULT 0;
 ALTER TABLE replies ADD COLUMN decision TEXT NOT NULL DEFAULT '' CHECK(decision IN ('','yes','no'));
 ALTER TABLE replies ADD COLUMN link_hash BLOB;
 ALTER TABLE replies ADD COLUMN link_expires INTEGER;
 CREATE UNIQUE INDEX reply_link ON replies(link_hash);
 CREATE VIEW current_replies AS SELECT * FROM replies r
 WHERE r.chat_id IS NULL OR NOT EXISTS (
   SELECT 1 FROM replies newer WHERE newer.chat_id=r.chat_id AND newer.id>r.id
 );
 CREATE TABLE visit_alerts (
   reply_id INTEGER NOT NULL,
   staff_id INTEGER NOT NULL,
   PRIMARY KEY(reply_id,staff_id)
 );
 CREATE TRIGGER clear_staff_alerts AFTER DELETE ON staff BEGIN
   DELETE FROM visit_alerts WHERE staff_id=OLD.chat_id;
 END;
 PRAGMA user_version=2;`)
		if err != nil {
			return err
		}
	} else if version != 2 {
		return fmt.Errorf("unsupported schema version %d", version)
	}
	return tx.Commit()
}

func importFiles(tx *sql.Tx, dir string) error {
	_, err := tx.Exec(`
 CREATE TABLE replies (
   id INTEGER PRIMARY KEY,
   received TEXT NOT NULL,
   chat_id INTEGER,
   update_id INTEGER UNIQUE,
   answers TEXT NOT NULL CHECK(json_valid(answers))
 );
 CREATE INDEX replies_by_chat ON replies(chat_id,id);
 CREATE TABLE chats (
   chat_id INTEGER PRIMARY KEY,
   state TEXT NOT NULL CHECK(json_valid(state))
 );
 CREATE TABLE staff (
   chat_id INTEGER PRIMARY KEY,
   role TEXT NOT NULL CHECK(role IN ('admin','organizer')),
   name TEXT NOT NULL
 );
 CREATE UNIQUE INDEX single_admin ON staff(role) WHERE role='admin';
 CREATE TABLE invites (
   digest BLOB PRIMARY KEY,
   name TEXT NOT NULL,
   expires INTEGER NOT NULL
 );
 PRAGMA user_version = 1;`)
	if err != nil {
		return err
	}
	chats := make(map[int64]usecase.Chat)
	data, err := os.ReadFile(filepath.Join(dir, "telegram.json"))
	if err == nil {
		if err = json.Unmarshal(data, &chats); err != nil {
			return err
		}
		if chats == nil {
			return errors.New("empty telegram state")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	owners := map[int64]int64{}
	for id, c := range chats {
		if err = saveState(tx, id, c); err != nil {
			return err
		}
		// Legacy replies had no owner. Only an exact, unique Telegram update can link them.
		if c.UpdateID != 0 {
			if _, exists := owners[c.UpdateID]; exists {
				owners[c.UpdateID] = 0
			} else {
				owners[c.UpdateID] = id
			}
		}
	}
	f, err := os.Open(filepath.Join(dir, "guests.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	rows := bufio.NewScanner(f)
	for line := 1; rows.Scan(); line++ {
		var rec struct {
			Received time.Time `json:"received"`
			UpdateID int64     `json:"telegramUpdateId"`
			domain.Reply
		}
		if err = json.Unmarshal(rows.Bytes(), &rec); err != nil {
			return fmt.Errorf("guests.jsonl line %d: %w", line, err)
		}
		if rec.Received.IsZero() || rec.Name == "" {
			return fmt.Errorf("incomplete guests.jsonl line %d", line)
		}
		answers, err := json.Marshal(rec.Reply)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(insertReply, rec.Received.UTC().Format(time.RFC3339Nano), owners[rec.UpdateID], rec.UpdateID, string(answers)); err != nil {
			return err
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	return nil
}
