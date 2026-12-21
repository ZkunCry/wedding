package storage_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wedding/internal/domain"
	"wedding/internal/storage"
	"wedding/internal/usecase"
)

func TestDeleteDoesNotReviveEarlierReplies(t *testing.T) {
	dir := t.TempDir()
	db, err := storage.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	if err = db.SetAdmin(1); err != nil {
		t.Fatal(err)
	}
	active := domain.Reply{Name: "Гость", Attendance: domain.Attending, Transfer: new("Нет"), Drinks: []string{"Вино"}}
	declined := domain.Reply{Name: "Гость", Attendance: domain.Declined, Drinks: []string{}}
	older, err := db.Save(active)
	if err != nil {
		t.Fatal(err)
	}
	for i, form := range []domain.Reply{active, active, declined} {
		if err = db.SaveChat(7, usecase.Chat{UpdateID: int64(i + 1), Subscribed: i != 2}, &form, ""); err != nil {
			t.Fatal(err)
		}
	}
	if alerts, err := db.PendingAlerts(); err != nil || len(alerts) != 1 || alerts[0].ReplyID != 4 {
		t.Fatal(alerts, err)
	}
	remove := func(number, wantChat int64) {
		t.Helper()
		expected, err := db.ReplyByID(number)
		if err != nil || expected == nil {
			t.Fatal(number, err)
		}
		if ok, chat, err := db.DeleteReply(1, number, expected); err != nil || !ok || chat != wantChat {
			t.Fatal(number, chat, err)
		}
	}
	remove(2, 0)
	if r, err := db.LatestReply(7); err != nil || r == nil || r.Confirmation != "no" {
		t.Fatal(r, err)
	}
	remove(4, 7)
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := storage.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	db = next
	if alerts, err := db.PendingAlerts(); err != nil || len(alerts) != 0 {
		t.Fatal(alerts, err)
	}
	if rows, err := db.CurrentGuests(); err != nil || len(rows) != 1 || rows[0].ID != 1 {
		t.Fatal(rows, err)
	}
	if r, err := db.LatestReply(7); err != nil || r != nil {
		t.Fatal("resurrected previous reply", r, err)
	}
	if r, err := db.ReplyByID(3); err != nil || r == nil {
		t.Fatal("removed unrelated reply", err)
	}
	if ok, err := db.Claim(7, older.Telegram, time.Now(), usecase.Chat{Subscribed: true}); err != nil || !ok {
		t.Fatal(err)
	}
	if r, err := db.LatestReply(7); err != nil || r == nil || r.Name != "Гость" {
		t.Fatal("could not link again", err)
	}
}

func TestMigration(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("telegram.json", `{"7":{"UpdateID":42,"Subscribed":true},"8":{"UpdateID":41,"Step":"name"}}`)
	web := `{"received":"2026-12-19T10:00:00Z","name":"Ирина","attendance":"Пока не знаю","drinks":[],"wishes":""}`
	telegram := `{"received":"2026-12-20T10:00:00Z","name":"Денис","telegramUpdateId":42,"attendance":"Пока не знаю","drinks":[],"wishes":""}`
	write("guests.jsonl", web+"\n{")
	if db, err := storage.Open(dir); err == nil {
		db.Close()
		t.Fatal("broken legacy input must roll back")
	}
	write("guests.jsonl", web+"\n"+telegram+"\n"+strings.Replace(telegram, "42", "40", 1))
	for range 2 {
		db, err := storage.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		_, count, err := db.List(0, 10)
		if err != nil || count != 3 {
			t.Fatal(count, err)
		}
		chats, err := db.Load()
		if err != nil || !chats[7].Subscribed || chats[8].Step != "name" {
			t.Fatal(chats, err)
		}
		r, err := db.LatestReply(7)
		if err != nil || r == nil || r.Name != "Денис" {
			t.Fatal(r, err)
		}
		if other, err := db.LatestReply(8); other != nil || err != nil {
			t.Fatal("ambiguous owner", err)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOrganizerAccess(t *testing.T) {
	db, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.SetAdmin(1); err != nil {
		t.Fatal(err)
	}
	if err = db.SetAdmin(2); err == nil {
		t.Fatal("second admin")
	}
	now := time.Now()
	bot, err := usecase.NewBot(db, now.Add(time.Hour), "Свадьба", "TestWeddingBot")
	if err != nil {
		t.Fatal(err)
	}
	var seq int64
	ask := func(id int64, cmd, expect string) string {
		t.Helper()
		seq++
		msg, err := bot.Handle(id, seq, cmd, now)
		if err != nil || !strings.Contains(msg.Text, expect) {
			t.Fatalf("%d: %s => %q (%v), expected %q", id, cmd, msg.Text, err, expect)
		}
		return msg.Text
	}
	for i := 1; i <= 11; i++ {
		if _, err := db.Save(domain.Reply{Name: fmt.Sprintf("Гость %d", i), Attendance: "Пока не знаю", Drinks: []string{}}); err != nil {
			t.Fatal(err)
		}
	}
	ask(1, "/start", "Меню администратора")
	ask(1, "Все анкеты", "Страница 1 из 2")
	ask(1, "/guests_2", "Страница 2 из 2")
	ask(1, "/guest_1", "Имя: Гость 1")
	ask(2, "/guests", "Доступ только")
	ask(2, "/guest_1", "Доступ только")
	ask(2, "/invite Я", "Доступ только")
	ask(2, "/my", "пока нет")
	invite := func() string {
		msg := ask(1, "/invite Антон", "https://t.me/TestWeddingBot?start=join_")
		_, p, _ := strings.Cut(msg, "?start=")
		return "/start " + p
	}
	expired := invite()
	now = now.Add(31 * time.Minute)
	ask(2, expired, "недействительна")
	token := invite()
	ask(2, token, "Меню организатора")
	ask(3, token, "недействительна")
	ask(2, "/guest 1", "Гость 1")
	ask(2, "/invite Ольга", "только администратор")
	ask(2, "/revoke_1", "только администратор")
	ask(1, "/organizers", "Выберите имя")
	ask(1, "/revoke_2", "отключён")
	ask(2, "/guest 1", "Доступ только")
	ask(2, "/start", "имя и фамилию")
	ask(2, "Ольга", "Придёте")
	ask(2, "Пока не знаю", "сохранён")
	ask(2, "/my", "Ольга")
	ask(3, "/my", "пока нет")
	ask(1, "/guest_12", "Ольга")
	ask(2, "/start", "имя и фамилию")
	ask(2, "/my", "Ольга")
	ask(2, "Иван", "Придёте")
	ask(2, "К сожалению, не смогу", "сохранён")
	ask(2, "Моя анкета", "Иван")
}
