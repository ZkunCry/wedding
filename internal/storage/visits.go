package storage

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"wedding/internal/domain"
	"wedding/internal/usecase"
)

const linkTTL = 24 * time.Hour

func replyToken() (string, []byte) {
	token := rand.Text()
	digest := sha256.Sum256([]byte(token))
	return token, digest[:]
}

func (s *Store) ReplyLink(id int64, now time.Time) (string, error) {
	token, digest := replyToken()
	res, err := s.db.Exec(`UPDATE replies SET link_hash=?,link_expires=?
 WHERE id=? AND chat_id IS NULL AND archived=0`, digest, now.Add(linkTTL).Unix(), id)
	if err != nil {
		return "", err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return "", err
	}
	return token, nil
}

func (s *Store) Claim(id int64, token string, now time.Time, c usecase.Chat) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	digest := sha256.Sum256([]byte(token))
	res, err := tx.Exec(`UPDATE replies SET chat_id=?,link_hash=NULL,link_expires=NULL,edit_hash=NULL,decline_hash=NULL
 WHERE link_hash=? AND link_expires>? AND chat_id IS NULL
 AND NOT EXISTS(SELECT 1 FROM current_replies WHERE chat_id=?)`, id, digest[:], now.Unix(), id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	if err = saveState(tx, id, c); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *Store) CurrentGuests() ([]usecase.Guest, error) {
	rows, err := s.db.Query("SELECT id,coalesce(chat_id,0),answers,asked,decision FROM current_replies")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var guests []usecase.Guest
	for rows.Next() {
		var g usecase.Guest
		var data []byte
		if err := rows.Scan(&g.ID, &g.ChatID, &data, &g.Asked, &g.Confirmation); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &g.Reply); err != nil {
			return nil, err
		}
		guests = append(guests, g)
	}
	return guests, rows.Err()
}

func (s *Store) SaveReminder(chatID int64, c usecase.Chat, replyID int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if replyID != 0 {
		if _, err = tx.Exec("UPDATE replies SET asked=1 WHERE id=? AND chat_id=?", replyID, chatID); err != nil {
			return err
		}
	}
	if err = saveState(tx, chatID, c); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Confirm(chatID, replyID int64, decision string) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE replies SET decision=? WHERE id=? AND chat_id=? AND asked=1 AND decision=''
 AND answers->>'attendance'=? AND id IN (SELECT id FROM current_replies)`, decision, replyID, chatID, domain.Attending)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	if decision == "no" {
		if err = queueChange(tx, replyID); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

func queueChange(tx *sql.Tx, replyID int64) error {
	_, err := tx.Exec("INSERT OR IGNORE INTO visit_alerts(reply_id,staff_id) SELECT ?,chat_id FROM staff", replyID)
	return err
}

func (s *Store) UpdateWeb(token string, r domain.Reply) (usecase.ReplyLinks, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return usecase.ReplyLinks{}, err
	}
	defer tx.Rollback()
	digest := sha256.Sum256([]byte(token))
	var id int64
	var previous, decision string
	err = tx.QueryRow(`SELECT id,answers->>'name',answers->>'attendance',decision FROM replies WHERE edit_hash=? AND chat_id IS NULL AND archived=0`, digest[:]).Scan(&id, &r.Name, &previous, &decision)
	if errors.Is(err, sql.ErrNoRows) {
		return usecase.ReplyLinks{}, usecase.ErrExpired
	}
	if err != nil {
		return usecase.ReplyLinks{}, err
	}
	if !r.Valid() {
		return usecase.ReplyLinks{}, usecase.ErrInvalid
	}
	data, err := json.Marshal(r)
	if err != nil {
		return usecase.ReplyLinks{}, err
	}
	if err = replaceAnswer(tx, id, previous, decision, r.Attendance, string(data)); err != nil {
		return usecase.ReplyLinks{}, err
	}
	telegram, hash := replyToken()
	if _, err = tx.Exec("UPDATE replies SET link_hash=?,link_expires=?,decline_hash=NULL WHERE id=?", hash, time.Now().Add(linkTTL).Unix(), id); err != nil {
		return usecase.ReplyLinks{}, err
	}
	return usecase.ReplyLinks{Edit: token, Telegram: telegram}, tx.Commit()
}

func (s *Store) DeclineWeb(token string) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	digest := sha256.Sum256([]byte(token))
	var id int64
	err = tx.QueryRow(`UPDATE replies SET decision='no', asked=0,
 answers=json_object('name',answers->>'name','attendance',?,'drinks',json('[]'),'wishes',''),
 edit_hash=NULL,decline_hash=NULL,link_hash=NULL,link_expires=NULL
 WHERE decline_hash=? AND chat_id IS NULL AND decision!='no' RETURNING id`, domain.Declined, digest[:]).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err = queueChange(tx, id); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *Store) PendingAlerts() ([]usecase.Alert, error) {
	rows, err := s.db.Query(`SELECT a.reply_id,a.staff_id,r.answers->>'name',CASE WHEN r.decision='no' THEN ? ELSE r.answers->>'attendance' END
 FROM visit_alerts a JOIN replies r ON r.id=a.reply_id JOIN staff s ON s.chat_id=a.staff_id`, domain.Declined)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []usecase.Alert
	for rows.Next() {
		var a usecase.Alert
		if err := rows.Scan(&a.ReplyID, &a.StaffID, &a.Name, &a.Attendance); err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, rows.Err()
}

func (s *Store) AlertSent(a usecase.Alert) error {
	_, err := s.db.Exec("DELETE FROM visit_alerts WHERE reply_id=? AND staff_id=? AND reply_id IN (SELECT id FROM replies WHERE CASE WHEN decision='no' THEN ? ELSE answers->>'attendance' END=?)", a.ReplyID, a.StaffID, domain.Declined, a.Attendance)
	return err
}
