package telegram

import (
	"context"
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

func TestPrivateSurvey(t *testing.T) {
	dir := t.TempDir()
	start := time.Now().Add(48 * time.Hour)
	var db *storage.Store
	reopen := func() *usecase.Bot {
		if db != nil {
			db.Close()
		}
		f, err := storage.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		db = f
		bot, err := usecase.NewBot(f, start, "Свадьба", "TestWeddingBot")
		if err != nil {
			t.Fatal(err)
		}
		return bot
	}
	bot := reopen()
	defer func() { db.Close() }()
	answers := []string{"/start rsvp", "Ирина", "Да, приду", "Нет", "Вино", "Я не пью алкоголь", "Да", "Орехи", "Пропустить"}
	sent := make(chan string, len(answers)+2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/getMe":
			fmt.Fprint(w, `{"ok":true,"result":{"username":"TestWeddingBot"}}`)
		case "/getUpdates":
			var in struct{ Offset, Limit int }
			json.NewDecoder(r.Body).Decode(&in)
			if in.Limit != 1 {
				t.Error("only one unconfirmed update can be replayed")
			}
			if in.Offset == 0 {
				fmt.Fprint(w, `{"ok":true,"result":[{"update_id":1,"message":{"chat":{"type":"group","id":9},"text":"/start"}}]}`)
				return
			}
			fmt.Fprintf(w, `{"ok":true,"result":[{"update_id":%d,"message":{"chat":{"type":"private","id":7},"from":{"id":7},"text":%q}}]}`, in.Offset, answers[in.Offset-2])
		case "/sendMessage":
			var out struct {
				ID   int64 `json:"chat_id"`
				Text string
			}
			json.NewDecoder(r.Body).Decode(&out)
			if out.ID != 7 {
				t.Error("wrong recipient")
			}
			sent <- out.Text
			fmt.Fprint(w, `{"ok":true,"result":{}}`)
		default:
			t.Error("unknown endpoint")
		}
	}))
	defer server.Close()
	client := &Client{base: server.URL + "/", http: server.Client()}
	ctx := t.Context()
	if name, err := client.Username(ctx); err != nil || name != "TestWeddingBot" {
		t.Fatal(name, err)
	}
	var offset int64
	for i := 0; i <= len(answers); i++ {
		if i == 4 {
			bot = reopen()
		}
		if err := client.poll(ctx, bot, &offset); err != nil {
			t.Fatal(err)
		}
	}
	if len(sent) != len(answers) {
		t.Fatal("unexpected message count", len(sent))
	}
	bot = reopen()
	offset--
	if err := client.poll(ctx, bot, &offset); err != nil {
		t.Fatal(err)
	}
	_, count, err := db.List(0, 10)
	if err != nil || count != 1 {
		t.Fatal("expected exactly one row", count, err)
	}
	result, err := db.LatestReply(7)
	if err != nil || result == nil {
		t.Fatal("missing reply", err)
	}
	if result.Name != "Ирина" || len(result.Drinks) != 1 || result.Drinks[0] != domain.Sober || *result.Allergies != "Орехи" {
		t.Fatal(result)
	}
}

type delivery struct {
	ids      []int64
	messages []usecase.Message
	fail     bool
}

func (s *delivery) Send(_ context.Context, id int64, m usecase.Message) error {
	if s.fail {
		return fmt.Errorf("offline")
	}
	s.ids = append(s.ids, id)
	s.messages = append(s.messages, m)
	return nil
}

func TestReminder(t *testing.T) {
	f, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2027, 7, 10, 16, 30, 0, 0, time.FixedZone("Surgut", 5*3600))
	defer f.Close()
	bot, err := usecase.NewBot(f, start, "Свадьба", "TestWeddingBot")
	if err != nil {
		t.Fatal(err)
	}
	for i, chat := range []struct {
		id   int64
		text string
	}{
		{7, "/start remind"}, {8, "/remind"}, {8, "/stop"},
		{9, "/start"}, {9, "Гость"}, {9, "К сожалению, не смогу"},
		{10, "/start"}, {10, "Ольга"}, {10, "Да, приду"}, {10, "Да"}, {10, "Готово"}, {10, "Нет"}, {10, "Пропустить"},
	} {
		if _, err := bot.Handle(chat.id, int64(i+1), chat.text, start.AddDate(0, -2, 0)); err != nil {
			t.Fatal(err)
		}
	}
	sender := &delivery{}
	month := time.Date(2027, 6, 10, 11, 30, 0, 0, time.UTC)
	if err := bot.Remind(t.Context(), month.Add(-time.Second), sender); err != nil || len(sender.ids) != 0 {
		t.Fatal("early confirmation request", err)
	}
	if err := bot.Remind(t.Context(), month, sender); err != nil || len(sender.ids) != 2 || sender.ids[0]+sender.ids[1] != 17 {
		t.Fatal("wrong recipients", sender.ids, err)
	}
	sender = &delivery{}
	week := time.Date(2027, 7, 3, 11, 30, 0, 0, time.UTC)
	for i, text := range []string{"/edit_name", "Ольга Иванова"} {
		if _, err := bot.Handle(10, int64(100+i), text, month.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := bot.Remind(t.Context(), week.Add(-time.Second), sender); err != nil || len(sender.ids) != 0 {
		t.Fatal("early follow-up", err)
	}
	if err := bot.Remind(t.Context(), week, sender); err != nil || len(sender.ids) != 1 || sender.ids[0] != 10 || sender.messages[0].VisitID == 0 || !strings.Contains(sender.messages[0].Text, "Ольга Иванова") {
		t.Fatal("missing confirmation buttons or unexpected recipient", err, sender)
	}
	bot, err = usecase.NewBot(f, start, "Свадьба", "TestWeddingBot")
	if err != nil {
		t.Fatal(err)
	}
	sender = &delivery{}
	due := start.Add(-24 * time.Hour)
	if err := bot.Remind(t.Context(), due.Add(-time.Second), sender); err != nil || len(sender.ids) != 0 {
		t.Fatal("early reminder")
	}
	sender.fail = true
	if err := bot.Remind(t.Context(), due, sender); err == nil {
		t.Fatal("expected failed delivery")
	}
	sender.fail = false
	if err := bot.Remind(t.Context(), due.Add(time.Minute), sender); err != nil {
		t.Fatal(err)
	}
	bot, err = usecase.NewBot(f, start, "Свадьба", "TestWeddingBot")
	if err != nil {
		t.Fatal(err)
	}
	if err := bot.Remind(t.Context(), due.Add(time.Hour), sender); err != nil {
		t.Fatal(err)
	}
	if len(sender.ids) != 2 || sender.ids[0]+sender.ids[1] != 17 {
		t.Fatal(sender.ids)
	}
	morning := time.Date(2027, 7, 10, 5, 0, 0, 0, time.UTC)
	sender = &delivery{}
	if err := bot.Remind(t.Context(), morning.Add(-time.Second), sender); err != nil || len(sender.ids) != 0 {
		t.Fatal("early morning", err)
	}
	if err := bot.Remind(t.Context(), morning, sender); err != nil || len(sender.ids) != 2 || sender.ids[0]+sender.ids[1] != 17 {
		t.Fatal(sender.ids, err)
	}
	for _, m := range sender.messages {
		if m.VisitID != 0 || !strings.Contains(m.Text, "Сегодня наша свадьба") || !strings.Contains(m.Text, "16:30") {
			t.Fatal(m)
		}
	}
	bot, err = usecase.NewBot(f, start, "Свадьба", "TestWeddingBot")
	if err != nil {
		t.Fatal(err)
	}
	if err := bot.Remind(t.Context(), start.Add(-time.Minute), sender); err != nil || len(sender.ids) != 2 {
		t.Fatal("duplicate morning reminder", err)
	}
}

func TestTokenIsNotLogged(t *testing.T) {
	client := New("secret-token")
	client.base = "http://127.0.0.1:0/botsecret-token/"
	_, err := client.Username(t.Context())
	if err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Fatal("unsafe error")
	}
}
