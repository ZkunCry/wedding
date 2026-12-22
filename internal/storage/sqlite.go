package storage

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"

	"wedding/internal/domain"
	"wedding/internal/usecase"
)

type Store struct{ db *sql.DB }

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "wedding.db")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = file.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err = initialize(db, dir); err != nil {
		db.Close()
		return nil, fmt.Errorf("open wedding database: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

const insertReply = `INSERT INTO replies(received,chat_id,update_id,answers)
 VALUES (?,nullif(?,0),nullif(?,0),?) ON CONFLICT(update_id) DO NOTHING`

func (s *Store) Save(r domain.Reply) (usecase.ReplyLinks, error) {
	data, err := json.Marshal(r)
	if err != nil {
		return usecase.ReplyLinks{}, err
	}
	now := time.Now().UTC()
	telegram, digest := replyToken()
	edit, editHash := replyToken()
	links := usecase.ReplyLinks{Telegram: telegram, Edit: edit}
	var declineHash []byte
	if r.Attendance != domain.Declined {
		links.Decline, declineHash = replyToken()
	}
	_, err = s.db.Exec("INSERT INTO replies(received,answers,link_hash,link_expires,decline_hash,edit_hash) VALUES(?,?,?,?,?,?)", now.Format(time.RFC3339Nano), string(data), digest, now.Add(linkTTL).Unix(), declineHash, editHash)
	return links, err
}

func (s *Store) LatestReply(chatID int64) (*domain.Reply, error) {
	return readReply(s.db.QueryRow("SELECT answers,decision,chat_id IS NOT NULL FROM current_replies WHERE chat_id=?", chatID))
}

func (s *Store) Load() (map[int64]usecase.Chat, error) {
	rows, err := s.db.Query("SELECT chat_id,state FROM chats")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	chats := make(map[int64]usecase.Chat)
	for rows.Next() {
		var id int64
		var data []byte
		var c usecase.Chat
		if err := rows.Scan(&id, &data); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &c); err != nil {
			return nil, err
		}
		chats[id] = c
	}
	return chats, rows.Err()
}

func saveState(tx *sql.Tx, id int64, c usecase.Chat) error {
	state, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO chats(chat_id,state) VALUES (?,?)
   ON CONFLICT(chat_id) DO UPDATE SET state=excluded.state`, id, string(state))
	return err
}

func (s *Store) SaveChat(id int64, c usecase.Chat, reply *domain.Reply, editField string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if reply != nil {
		data, err := json.Marshal(reply)
		if err != nil {
			return err
		}
		if editField != "" {
			err = updateReply(tx, id, reply.Attendance, string(data), editField)
		} else {
			err = submitReply(tx, id, c.UpdateID, reply.Attendance, string(data))
		}
		if err != nil {
			return err
		}
	}
	if err = saveState(tx, id, c); err != nil {
		return err
	}
	return tx.Commit()
}

func submitReply(tx *sql.Tx, id, updateID int64, attendance, answers string) error {
	var previous string
	err := tx.QueryRow("SELECT CASE WHEN decision='no' THEN ? ELSE answers->>'attendance' END FROM current_replies WHERE chat_id=?", domain.Declined, id).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	res, err := tx.Exec(insertReply, time.Now().UTC().Format(time.RFC3339Nano), id, updateID, answers)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if previous == "" {
		return nil
	}
	number, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM visit_alerts WHERE reply_id IN (SELECT id FROM replies WHERE chat_id=?)", id); err != nil {
		return err
	}
	if previous == attendance {
		return nil
	}
	if attendance == domain.Declined {
		if _, err = tx.Exec("UPDATE replies SET decision='no' WHERE id=?", number); err != nil {
			return err
		}
	}
	return queueChange(tx, number)
}

func updateReply(tx *sql.Tx, chatID int64, attendance, answers, field string) error {
	var replyID int64
	var previous, decision string
	if err := tx.QueryRow("SELECT id,answers->>'attendance',decision FROM current_replies WHERE chat_id=?", chatID).Scan(&replyID, &previous, &decision); err != nil {
		return err
	}
	if decision == "no" && field != "joining" && field != "attendance" {
		_, err := tx.Exec("UPDATE replies SET answers=? WHERE id=?", answers, replyID)
		return err
	}
	return replaceAnswer(tx, replyID, previous, decision, attendance, answers)
}

func replaceAnswer(tx *sql.Tx, id int64, previous, decision, attendance, answers string) error {
	if decision == "no" {
		previous = domain.Declined
	}
	changed := previous != attendance
	if changed {
		decision = ""
		if attendance == domain.Declined {
			decision = "no"
		}
		if err := queueChange(tx, id); err != nil {
			return err
		}
	}
	_, err := tx.Exec("UPDATE replies SET answers=?,decision=?,asked=CASE WHEN ? THEN 0 ELSE asked END WHERE id=?", answers, decision, changed, id)
	return err
}
