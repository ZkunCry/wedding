package storage

import (
	"database/sql"
	"encoding/json"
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

func (s *Store) Save(r domain.Reply) (string, error) {
	data, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	var token string
	var digest []byte
	if r.Attendance == domain.Attending {
		token, digest = replyToken()
	}
	_, err = s.db.Exec("INSERT INTO replies(received,answers,link_hash,link_expires) VALUES(?,?,?,?)", now.Format(time.RFC3339Nano), string(data), digest, now.Add(linkTTL).Unix())
	return token, err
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
			_, err = tx.Exec(insertReply, time.Now().UTC().Format(time.RFC3339Nano), id, c.UpdateID, string(data))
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

func updateReply(tx *sql.Tx, chatID int64, attendance, answers, field string) error {
	var replyID int64
	var previous, decision string
	if err := tx.QueryRow("SELECT id,answers->>'attendance',decision FROM current_replies WHERE chat_id=?", chatID).Scan(&replyID, &previous, &decision); err != nil {
		return err
	}
	reset := previous != attendance || field == "joining" && decision == "no"
	if previous == domain.Attending && decision != "no" && attendance == domain.Declined {
		if err := queueRefusal(tx, replyID); err != nil {
			return err
		}
		decision = "no"
	} else if reset {
		decision = ""
		if _, err := tx.Exec("DELETE FROM visit_alerts WHERE reply_id=?", replyID); err != nil {
			return err
		}
	}
	_, err := tx.Exec("UPDATE replies SET answers=?,decision=?,asked=CASE WHEN ? THEN 0 ELSE asked END WHERE id=? AND chat_id=?", answers, decision, reset, replyID, chatID)
	return err
}
