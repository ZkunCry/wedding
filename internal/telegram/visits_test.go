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

func TestVisitButtonsAndAlerts(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	start := now.Add(7 * 24 * time.Hour)
	db, err := storage.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	if err = db.SetAdmin(1); err != nil {
		t.Fatal(err)
	}
	invite, err := db.Invite("Организатор", now)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := db.Redeem(2, invite, now); err != nil || !ok {
		t.Fatal(err)
	}
	bot, err := usecase.NewBot(db, start, "10 июля · Сбор в 16:30", "TestBot")
	if err != nil {
		t.Fatal(err)
	}
	transfer, allergy := "Да", "Орехи"
	reply := domain.Reply{Name: "Ирина", Attendance: domain.Attending, Transfer: &transfer, Drinks: []string{"Водка", "Вино"}, Allergies: &allergy, Wishes: "Без сахара"}
	links, err := db.Save(reply)
	if err != nil {
		t.Fatal(err)
	}
	if msg, err := bot.Handle(7, 101, "/start claim_"+links.Telegram, now); err != nil || !strings.Contains(msg.Text, "привязана") {
		t.Fatal(msg, err)
	}
	if msg, err := bot.Handle(8, 102, "/start claim_"+links.Telegram, now); err != nil || !strings.Contains(msg.Text, "недействительна") {
		t.Fatal(msg, err)
	}
	if msg, err := bot.Handle(8, 103, "/my", now); err != nil || strings.Contains(msg.Text, "Ирина") {
		t.Fatal(msg, err)
	}
	type outgoing struct {
		ChatID int64 `json:"chat_id"`
		Text   string
		Markup struct {
			Keys [][]map[string]string `json:"inline_keyboard"`
		} `json:"reply_markup"`
	}
	sent := make(chan outgoing, 12)
	callbacks := make(chan int, 5)
	edits := make(chan int, 5)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/getUpdates":
			var in struct {
				Offset int
				Types  []string `json:"allowed_updates"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || !strings.Contains(strings.Join(in.Types, ","), "callback_query") {
				t.Error("missing callback updates")
			}
			actor := 7
			if in.Offset == 0 {
				actor = 99
			}
			fmt.Fprintf(w, `{"ok":true,"result":[{"update_id":%d,"callback_query":{"id":"a","from":{"id":%d},"message":{"message_id":12,"chat":{"id":7,"type":"private"}},"data":"visit:1:no"}}]}`, in.Offset, actor)
			return
		case "/sendMessage":
			var m outgoing
			if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
				t.Error(err)
			}
			sent <- m
			if m.ChatID == 2 {
				http.Error(w, "retry", 503)
				return
			}
		case "/answerCallbackQuery":
			callbacks <- 1
		case "/editMessageReplyMarkup":
			var edit struct {
				outgoing
				ID int `json:"message_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&edit); err != nil || edit.ChatID != 7 || edit.ID != 12 || edit.Markup.Keys == nil || len(edit.Markup.Keys) != 0 {
				t.Error("expected removal of confirmation buttons", err)
			}
			edits <- 1
		default:
			t.Error(r.URL.Path)
		}
		fmt.Fprint(w, `{"ok":true,"result":true}`)
	}))
	defer server.Close()
	client := &Client{base: server.URL + "/", http: server.Client()}
	if err = bot.Remind(t.Context(), now, client); err != nil || len(sent) != 1 {
		t.Fatal(err, len(sent))
	}
	m := <-sent
	keys := m.Markup.Keys
	if m.ChatID != 7 || len(keys) != 2 || keys[0][0]["text"] != "Да, приду" || keys[1][0]["text"] != "Нет, планы поменялись" || keys[1][0]["callback_data"] != "visit:1:no" {
		t.Fatal(m)
	}
	for _, part := range []string{"16:30", "Ирина", "Трансфер: Да", "Водка, Вино", "Орехи", "Без сахара", "подтверждаете"} {
		if !strings.Contains(m.Text, part) {
			t.Fatal(m.Text)
		}
	}
	var offset int64
	if err = client.poll(t.Context(), bot, &offset); err != nil || len(sent) != 0 || len(edits) != 0 {
		t.Fatal("forged click", err)
	}
	if err = client.poll(t.Context(), bot, &offset); err != nil || len(sent) != 2 || len(callbacks) != 2 || len(edits) != 1 {
		t.Fatal(err, len(sent))
	}
	for range 2 {
		alert := <-sent
		if (alert.ChatID != 1 && alert.ChatID != 2) || !strings.Contains(alert.Text, "Ирина") || !strings.Contains(alert.Text, "/guest_1") || strings.Contains(alert.Text, "Орехи") {
			t.Fatal(alert)
		}
	}
	db.Close()
	db, err = storage.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	bot, err = usecase.NewBot(db, start, "Свадьба", "TestBot")
	if err != nil {
		t.Fatal(err)
	}
	if _, changed, err := bot.Confirm(7, 1, "yes", now); err != nil || changed {
		t.Fatal(err)
	}
	sender := &delivery{}
	if err = bot.Remind(t.Context(), start.Add(-time.Hour), sender); err != nil || len(sender.ids) != 1 || sender.ids[0] != 2 {
		t.Fatal(sender.ids, err)
	}
	if err = bot.Remind(t.Context(), start.Add(-time.Minute), sender); err != nil || len(sender.ids) != 1 {
		t.Fatal("duplicate reminder", sender.ids, err)
	}
	stats, err := bot.Handle(1, 111, "/stats", now)
	if err != nil || !strings.Contains(stats.Text, "изменили планы: 1") || !strings.Contains(stats.Text, "Водка: 0") {
		t.Fatal(stats, err)
	}
}

func TestStatsAndOwnership(t *testing.T) {
	db, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	if err = db.SetAdmin(1); err != nil {
		t.Fatal(err)
	}
	bot, err := usecase.NewBot(db, now.Add(8*24*time.Hour), "Свадьба", "TestBot")
	if err != nil {
		t.Fatal(err)
	}
	var seq int64
	ask := func(chat int64, cmd string) string {
		t.Helper()
		seq++
		msg, err := bot.Handle(chat, seq, cmd, now)
		if err != nil {
			t.Fatal(err)
		}
		return msg.Text
	}
	for _, cmd := range []string{"/start", "Олег", "Пока не знаю", "/start", "Олег", "Да, приду", "Да", "Водка", "Виски", "Готово", "Да", "Орехи", "Постное меню"} {
		ask(7, cmd)
	}
	transfer, no := "Нет", "Нет"
	r := domain.Reply{Name: "Елена", Attendance: domain.Attending, Transfer: &transfer, Drinks: []string{domain.Sober}, Allergies: &no}
	links, err := db.Save(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Save(domain.Reply{Name: "Мария", Attendance: "Пока не знаю", Drinks: []string{}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ask(7, "/stats"), "Доступ только") {
		t.Fatal("guest saw stats")
	}
	if !strings.Contains(ask(7, "/link_3"), "Доступ только") {
		t.Fatal("guest claimed someone else's reply")
	}
	if !strings.Contains(ask(1, "/guest_3"), "Создайте личную ссылку") {
		t.Fatal("no admin link")
	}
	_, claim, ok := strings.Cut(ask(1, "/link_3"), "?start=")
	if !ok {
		t.Fatal("missing claim link")
	}
	if !strings.Contains(ask(8, "/start claim_"+links.Telegram), "недействительна") {
		t.Fatal("old token accepted")
	}
	if !strings.Contains(ask(8, "/start "+claim), "привязана") {
		t.Fatal("new link failed")
	}
	if err = bot.Remind(t.Context(), now, &delivery{}); err != nil {
		t.Fatal(err)
	}
	if _, changed, err := bot.Confirm(8, 2, "no", now); err != nil || changed {
		t.Fatal(err)
	}
	if m, changed, err := bot.Confirm(7, 2, "yes", now); err != nil || !changed || !strings.Contains(m, "подтверждён") {
		t.Fatal(m, err)
	}
	if alerts, err := db.PendingAlerts(); err != nil || len(alerts) != 0 {
		t.Fatal(alerts, err)
	}
	report := ask(1, "Статистика")
	for _, want := range []string{"Актуальных анкет: 3", "Ожидаем гостей: 2", "Пока не решили: 1", "Подтвердили: 1", "Ждём ответа: 1", "Водка: 1", "Виски: 1", "Вино: 0", "Я не пью алкоголь: 1", "Трансфер нужен: 1 · не нужен: 1", "Указаны: 1 · нет: 1", "Пожелания: есть — 1 · нет — 1"} {
		if !strings.Contains(report, want) {
			t.Fatalf("missing %q in %s", want, report)
		}
	}
	if !strings.Contains(ask(7, "/my"), "Визит подтверждён") {
		t.Fatal("missing confirmation")
	}
}

func TestUndecidedAndChangedPlans(t *testing.T) {
	db, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	start := now.AddDate(0, 2, 0)
	month := start.AddDate(0, -1, 0)
	if err = db.SetAdmin(1); err != nil {
		t.Fatal(err)
	}
	invite, err := db.Invite("Организатор", now)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := db.Redeem(2, invite, now); err != nil || !ok {
		t.Fatal(err)
	}
	bot, err := usecase.NewBot(db, start, "Свадьба", "TestBot")
	if err != nil {
		t.Fatal(err)
	}
	handle := func(id, seq int64, cmd string, at time.Time) usecase.Message {
		t.Helper()
		m, err := bot.Handle(id, seq, cmd, at)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	for chat, answer := range map[int64]string{7: domain.Unsure, 8: domain.Declined} {
		links, err := db.Save(domain.Reply{Name: "Ирина", Attendance: answer, Drinks: []string{}})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(handle(chat, 1, "/start claim_"+links.Telegram, now).Text, "привязана") {
			t.Fatal("claim failed")
		}
	}
	d := &delivery{}
	remind := func(at time.Time, want int) {
		t.Helper()
		if err := bot.Remind(t.Context(), at, d); err != nil || len(d.ids) != want {
			t.Fatal(err, d.ids)
		}
	}
	remind(month.Add(-time.Minute), 0)
	remind(month, 1)
	if d.ids[0] != 7 || d.messages[0].VisitID != 0 || d.messages[0].Buttons[0][0].Action != "/edit_attendance" {
		t.Fatal(d)
	}
	bot, err = usecase.NewBot(db, start, "Свадьба", "TestBot")
	if err != nil {
		t.Fatal(err)
	}
	remind(start.AddDate(0, 0, -7), 1)
	remind(start.Add(-time.Hour), 1)
	for i, cmd := range []string{"/edit_attendance", domain.Attending, "Да", "Вино", "Готово", "Нет", "Пропустить"} {
		handle(7, int64(i+2), cmd, start.Add(-time.Hour))
	}
	if err := bot.SendAlerts(t.Context(), d); err != nil || len(d.ids) != 3 {
		t.Fatal(err, d.ids)
	}
	for i, id := range d.ids[1:] {
		if (id != 1 && id != 2) || !strings.Contains(d.messages[i+1].Text, domain.Attending) {
			t.Fatal(d)
		}
	}
	stats := handle(1, 151, "/stats", start.Add(-time.Hour)).Text
	for _, part := range []string{"Актуальных анкет: 2", "Ожидаем гостей: 1", "Вино: 1", "Пока не решили: 0"} {
		if !strings.Contains(stats, part) {
			t.Fatal(stats)
		}
	}
}
