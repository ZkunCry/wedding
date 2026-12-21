package telegram

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wedding/internal/domain"
	"wedding/internal/storage"
	"wedding/internal/usecase"
)

func testMenu(t *testing.T) (*storage.Store, *usecase.Bot) {
	t.Helper()
	db, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = db.SetAdmin(1); err != nil {
		t.Fatal(err)
	}
	bot, err := usecase.NewBot(db, time.Now().AddDate(0, 3, 0), "Свадьба", "TestWeddingBot")
	if err != nil {
		t.Fatal(err)
	}
	return db, bot
}

func findButton(t *testing.T, m usecase.Message, label string) string {
	t.Helper()
	for _, row := range m.Buttons {
		for _, button := range row {
			if len(button.Action) > 64 {
				t.Fatal("oversized callback", button)
			}
			if button.Label == label {
				return button.Action
			}
		}
	}
	t.Fatalf("button %q missing in %+v", label, m)
	return ""
}

func TestAdminButtons(t *testing.T) {
	db, bot := testMenu(t)
	for i := 1; i <= 11; i++ {
		if _, err := db.Save(domain.Reply{Name: fmt.Sprintf("Гость %d", i), Attendance: domain.Attending}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	var seq int64
	click := func(id int64, action string) usecase.Message {
		t.Helper()
		seq++
		m, err := bot.Click(id, seq, action, now)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	menu := click(1, "/menu")
	page := click(1, findButton(t, menu, "Все анкеты"))
	page = click(1, findButton(t, page, "Далее →"))
	cardAction := findButton(t, page, "№1 · Гость 1 · Придёт")
	card := click(1, cardAction)
	if !strings.Contains(card.Text, "Гость 1") || findButton(t, card, "К списку") != "/guests_2" {
		t.Fatal(card)
	}
	linkAction := findButton(t, card, "Создать ссылку для гостя")
	linked := click(1, linkAction)
	if !strings.Contains(linked.Text, "?start=claim_") {
		t.Fatal("missing link")
	}
	body, err := json.Marshal(messageBody(1, linked))
	if err != nil || !strings.Contains(string(body), `"copy_text":{"text":"https://t.me/TestWeddingBot?start=claim_`) || strings.Contains(string(body), `"callback_data":"https`) {
		t.Fatal("missing copy button", err)
	}
	if !strings.Contains(click(1, findButton(t, menu, "Пригласить")).Text, "Напишите имя") {
		t.Fatal("missing invite hint")
	}
	seq++
	invite, err := bot.Handle(1, seq, "Антон", now)
	if err != nil {
		t.Fatal(err)
	}
	_, token, ok := strings.Cut(invite.Text, "?start=")
	if !ok {
		t.Fatal("no invitation")
	}
	seq++
	organizer, err := bot.Handle(2, seq, "/start "+token, now)
	if err != nil {
		t.Fatal(err)
	}
	findButton(t, organizer, "Статистика")
	if !strings.Contains(click(2, cardAction).Text, "Гость 1") || !strings.Contains(click(2, linkAction).Text, "только администратор") {
		t.Fatal("organizer rights")
	}
	people := click(1, findButton(t, menu, "Организаторы"))
	confirm := click(1, findButton(t, people, "Антон · 2"))
	click(1, findButton(t, confirm, "Отмена"))
	if role, err := db.Role(2); err != nil || role != "organizer" {
		t.Fatal("premature revoke", err)
	}
	click(1, findButton(t, confirm, "Да, отозвать"))
	for _, action := range []string{cardAction, "/stats", "/organizers", "/guests", "/invite", linkAction} {
		if !strings.Contains(click(2, action).Text, "Доступ только") {
			t.Fatal("stale button after revoke", action)
		}
	}
}

func TestGuestButtons(t *testing.T) {
	db, bot := testMenu(t)
	now := time.Now()
	var seq int64
	var m usecase.Message
	input := func(value string, click bool) {
		t.Helper()
		var err error
		seq++
		if click {
			m, err = bot.Click(9, seq, value, now)
		} else {
			m, err = bot.Handle(9, seq, value, now)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	tap := func(label string) { t.Helper(); input(findButton(t, m, label), true) }
	input("/menu", false)
	tap("Помощь")
	tap("Заполнить анкету")
	input("Ирина", false)
	stale := findButton(t, m, "К сожалению, не смогу")
	tap("Да, приду")
	input(stale, true)
	if !strings.Contains(m.Text, "устарела") {
		t.Fatal(m)
	}
	tap("Продолжить анкету")
	tap("Да")
	tap("Водка")
	tap("Главное меню")
	tap("Продолжить анкету")
	tap("Готово")
	tap("Назад")
	tap("Вино")
	tap("Готово")
	tap("Нет")
	tap("Пропустить")
	tap("Моя анкета")
	if !strings.Contains(m.Text, "Водка, Вино") {
		t.Fatal(m)
	}
	tap("Напоминания")
	tap("Отключить напоминания")
	if chats, err := db.Load(); err != nil || chats[9].Subscribed {
		t.Fatal("mute", err)
	}
	tap("Включить снова")
	tap("Главное меню")
	tap("Моя анкета")
	tap("Заполнить заново")
	input("Ирина", false)
	tap("Да, приду")
	tap("Нет")
	tap("Виски")
	tap("Назад")
	tap("Назад")
	tap("Пока не знаю")
	if r, err := db.LatestReply(9); err != nil || r.Attendance != "Пока не знаю" || len(r.Drinks) != 0 || r.Transfer != nil {
		t.Fatal("unexpected reply", r, err)
	}
}

func TestEditSavedAnswers(t *testing.T) {
	db, bot := testMenu(t)
	now := time.Now()
	start := now.AddDate(0, 3, 0)
	data := domain.Reply{Name: "Анна", Attendance: domain.Attending, Transfer: new("Да"), Drinks: []string{domain.Sober}, Allergies: new("Нет"), Wishes: "Овощи"}
	links, err := db.Save(data)
	if err != nil {
		t.Fatal(err)
	}
	var seq int64
	var m usecase.Message
	send := func(text string) {
		t.Helper()
		seq++
		if strings.HasPrefix(text, "/") || strings.HasPrefix(text, "answer:") {
			m, err = bot.Click(9, seq, text, now)
		} else {
			m, err = bot.Handle(9, seq, text, now)
		}
		if err != nil {
			t.Fatal(text, err)
		}
	}
	tap := func(label string) { t.Helper(); send(findButton(t, m, label)) }
	m, err = bot.Handle(9, 100, "/start claim_"+links.Telegram, now)
	if err != nil {
		t.Fatal(err)
	}
	tap("Моя анкета")
	tap("Изменить ответ")
	tap("Имя и фамилия")
	send("Анна Петрова")
	tap("Изменить ещё один ответ")
	tap("Напитки")
	tap("Вино")
	bot, err = usecase.NewBot(db, start, "Свадьба", "TestWeddingBot")
	if err != nil {
		t.Fatal(err)
	}
	tap("Готово")
	tap("Изменить ещё один ответ")
	tap("Аллергии и непереносимость")
	tap("Да")
	send("Молоко")
	tap("Изменить ещё один ответ")
	tap("Пожелания")
	tap("Убрать пожелания")
	tap("Изменить ещё один ответ")
	tap("Напитки")
	tap("Водка")
	tap("Отменить")
	now = start.AddDate(0, -1, 0)
	sender := &delivery{}
	if err = bot.Remind(t.Context(), now, sender); err != nil || len(sender.messages) != 1 {
		t.Fatal(sender, err)
	}
	if _, changed, err := bot.Confirm(9, 1, "yes", now); err != nil || !changed {
		t.Fatal(err)
	}
	send("/edit")
	tap("Трансфер")
	tap("Нет")
	rows, err := db.CurrentGuests()
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	r := rows[0]
	if r.ID != 1 || r.Name != "Анна Петрова" || r.Confirmation != "yes" || *r.Transfer != "Нет" || *r.Allergies != "Молоко" || r.Wishes != "" || strings.Join(r.Drinks, ",") != "Вино" {
		t.Fatal(r)
	}
	if _, count, err := db.List(0, 10); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	if err = bot.Remind(t.Context(), start.AddDate(0, 0, -7), sender); err != nil || len(sender.messages) != 1 {
		t.Fatal("confirmed guest asked again", err)
	}
	if err = db.SetAdmin(1); err != nil {
		t.Fatal(err)
	}
	send("/edit")
	tap("Участие")
	tap(domain.Declined)
	if alerts, err := db.PendingAlerts(); err != nil || len(alerts) != 1 || alerts[0].StaffID != 1 {
		t.Fatal(alerts, err)
	}
	if err = bot.Remind(t.Context(), start.Add(-time.Hour), sender); err != nil || len(sender.ids) != 2 || sender.ids[1] != 1 {
		t.Fatal("unexpected recipient", sender.ids, err)
	}
	send("/edit")
	tap("Участие")
	tap(domain.Attending)
	tap("Нет")
	tap(domain.Sober)
	tap("Нет")
	tap("Пропустить")
	if r, err := db.LatestReply(9); err != nil || r.Attendance != domain.Attending || r.Confirmation != "" || r.Name != "Анна Петрова" {
		t.Fatal(r, err)
	}
}

func TestMenuTelegram(t *testing.T) {
	_, bot := testMenu(t)
	var updates, acks, edits int
	var commands []command
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/getMyCommands":
			if commands == nil {
				commands = []command{{"start", "Start"}}
			}
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": commands})
			return
		case "/setMyCommands":
			var in struct {
				Commands []command
				Scope    struct{ Type string }
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Scope.Type != "all_private_chats" {
				t.Error("wrong commands scope", err)
			}
			commands = in.Commands
			updates++
		case "/answerCallbackQuery":
			acks++
		case "/editMessageText":
			var in struct {
				ID     int64 `json:"message_id"`
				Markup struct {
					Keys [][]map[string]string `json:"inline_keyboard"`
				} `json:"reply_markup"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.ID != 14 || len(in.Markup.Keys) == 0 || in.Markup.Keys[0][0]["callback_data"] != "/guests" {
				t.Error("invalid menu", err)
			}
			edits++
		default:
			t.Error(r.URL.Path)
		}
		fmt.Fprint(w, `{"ok":true,"result":true}`)
	}))
	defer server.Close()
	client := &Client{base: server.URL + "/", http: server.Client()}
	for range 2 {
		if err := client.menuCommands(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	var q callback
	q.ID, q.Message.ID, q.Message.Chat.ID, q.Message.Chat.Type, q.Data = "test", 14, 1, "private", "/menu"
	for seq, actor := range []int64{9, 1} {
		q.From.ID = actor
		if err := client.handleButton(t.Context(), bot, int64(seq+1), &q); err != nil {
			t.Fatal(err)
		}
	}
	if edits != 1 || acks != 2 || updates != 1 || len(commands) != 8 || commands[0].Name != "start" {
		t.Fatal(edits, acks, updates, commands)
	}
}
