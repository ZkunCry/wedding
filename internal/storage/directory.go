package storage

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"wedding/internal/domain"
	"wedding/internal/usecase"
)

func (s *Store) Role(id int64) (string, error) {
	var role string
	err := s.db.QueryRow("SELECT role FROM staff WHERE chat_id=?", id).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return role, err
}

func (s *Store) SetAdmin(id int64) error {
	if id <= 0 {
		return errors.New("администратору нужен положительный Telegram ID")
	}
	if role, err := s.Role(id); err != nil || role == "admin" {
		return err
	}
	_, err := s.db.Exec("INSERT INTO staff(chat_id,role,name) VALUES(?,'admin','Администратор')", id)
	return err
}

func (s *Store) Invite(name string, now time.Time) (string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM invites WHERE expires<=? OR name=?", now.Unix(), name); err != nil {
		return "", err
	}
	token := rand.Text()
	digest := sha256.Sum256([]byte(token))
	if _, err = tx.Exec("INSERT INTO invites(digest,name,expires) VALUES(?,?,?)", digest[:], name, now.Add(30*time.Minute).Unix()); err != nil {
		return "", err
	}
	return token, tx.Commit()
}

func (s *Store) Redeem(id int64, token string, now time.Time) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	digest := sha256.Sum256([]byte(token))
	var name string
	err = tx.QueryRow("DELETE FROM invites WHERE digest=? AND expires>? RETURNING name", digest[:], now.Unix()).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	result, err := tx.Exec("INSERT INTO staff(chat_id,role,name) VALUES (?,'organizer',?) ON CONFLICT DO NOTHING", id, name)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	return true, tx.Commit()
}

func (s *Store) Organizers() ([]usecase.Organizer, error) {
	rows, err := s.db.Query("SELECT chat_id,name FROM staff WHERE role='organizer' ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var people []usecase.Organizer
	for rows.Next() {
		var p usecase.Organizer
		if err = rows.Scan(&p.ID, &p.Name); err != nil {
			return nil, err
		}
		people = append(people, p)
	}
	return people, rows.Err()
}

func (s *Store) Revoke(id int64) error {
	_, err := s.db.Exec("DELETE FROM staff WHERE role='organizer' AND chat_id=?", id)
	return err
}

func (s *Store) List(offset, limit int) ([]usecase.Summary, int, error) {
	rows, err := s.db.Query(`SELECT id,answers->>'name',answers->>'attendance',decision,count(*) OVER()
 FROM replies ORDER BY id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var guests []usecase.Summary
	var total int
	for rows.Next() {
		var guest usecase.Summary
		if err = rows.Scan(&guest.ID, &guest.Name, &guest.Attendance, &guest.Confirmation, &total); err != nil {
			return nil, 0, err
		}
		guests = append(guests, guest)
	}
	return guests, total, rows.Err()
}

func (s *Store) ReplyByID(id int64) (*domain.Reply, error) {
	return readReply(s.db.QueryRow("SELECT answers,decision,chat_id IS NOT NULL FROM replies WHERE id=?", id))
}

// DeleteReply returns the chat to evict only when its active reply was removed.
func (s *Store) DeleteReply(adminID, replyID int64, expected *domain.Reply) (bool, int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, 0, err
	}
	defer tx.Rollback()
	current, err := readReply(tx.QueryRow(`SELECT answers,decision,chat_id IS NOT NULL FROM replies WHERE id=?
 AND EXISTS(SELECT 1 FROM staff WHERE chat_id=? AND role='admin')`, replyID, adminID))
	if err != nil || current == nil || !reflect.DeepEqual(current, expected) {
		return false, 0, err
	}
	var chatID int64
	if err = tx.QueryRow("SELECT coalesce((SELECT chat_id FROM current_replies WHERE id=?),0)", replyID).Scan(&chatID); err != nil {
		return false, 0, err
	}
	if chatID != 0 {
		// Earlier versions remain visible to staff but cannot become active again.
		if _, err = tx.Exec("UPDATE replies SET archived=1 WHERE chat_id=? AND id<?", chatID, replyID); err != nil {
			return false, 0, err
		}
		if _, err = tx.Exec("DELETE FROM chats WHERE chat_id=?", chatID); err != nil {
			return false, 0, err
		}
	}
	if _, err = tx.Exec("DELETE FROM replies WHERE id=?", replyID); err != nil {
		return false, 0, err
	}
	return true, chatID, tx.Commit()
}

func readReply(row *sql.Row) (*domain.Reply, error) {
	var data []byte
	var r domain.Reply
	err := row.Scan(&data, &r.Confirmation, &r.Linked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(data, &r); err != nil {
		return nil, err
	}
	return &r, nil
}
