package telegram

import (
	"strings"
	"testing"
	"time"

	"wedding/internal/domain"
	"wedding/internal/usecase"
)

func TestDeleteReply(t *testing.T) {
	db, bot := testMenu(t)
	now := time.Now()
	invite, err := db.Invite("Иван", now)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := db.Redeem(2, invite, now); err != nil || !ok {
		t.Fatal(err)
	}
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
	data := domain.Reply{Name: "Тест", Attendance: domain.Attending, Transfer: new("Да"), Drinks: []string{"Вино"}}
	links, err := db.Save(data)
	if err != nil {
		t.Fatal(err)
	}
	card := click(1, "/guest_1")
	ask := findButton(t, card, "Удалить анкету")
	question := click(1, ask)
	yes := findButton(t, question, "Да, удалить")
	for _, id := range []int64{2, 7} {
		click(id, ask)
		click(id, yes)
		if ok, _, err := db.DeleteReply(id, 1, &data); err != nil || ok {
			t.Fatal("permission bypass", err)
		}
	}
	click(1, findButton(t, question, "Отмена"))
	click(1, yes)
	if r, err := db.ReplyByID(1); err != nil || r == nil {
		t.Fatal("cancelled deletion", err)
	}
	yes = findButton(t, click(1, ask), "Да, удалить")
	now = now.Add(6 * time.Minute)
	if !strings.Contains(click(1, yes).Text, "устарела") {
		t.Fatal("expired confirmation")
	}
	yes = findButton(t, click(1, ask), "Да, удалить")
	if _, err = bot.Handle(7, 100, "/start claim_"+links.Telegram, now); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(click(1, yes).Text, "устарела") {
		t.Fatal("changed reply deleted")
	}
	click(7, "/edit_name")
	yes = findButton(t, click(1, ask), "Да, удалить")
	if !strings.Contains(click(1, yes).Text, "удалена") {
		t.Fatal("not deleted")
	}
	if !strings.Contains(click(7, "/my").Text, "пока нет") {
		t.Fatal("still linked")
	}
	if !strings.Contains(click(1, "/stats").Text, "Актуальных анкет: 0") {
		t.Fatal("still counted")
	}
	if _, n, err := db.List(0, 10); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if chats, err := db.Load(); err != nil || chats[7].Subscribed || chats[7].Draft.Name != "" {
		t.Fatal(chats, err)
	}
	sender := &delivery{}
	if err = bot.Remind(t.Context(), now.AddDate(0, 3, -2), sender); err != nil || len(sender.ids) != 0 {
		t.Fatal(sender.ids, err)
	}
	if _, err = db.Save(data); err != nil {
		t.Fatal(err)
	}
	click(1, yes)
	if r, err := db.ReplyByID(2); err != nil || r == nil {
		t.Fatal("reused id or replayed deletion", err)
	}
	if r, err := db.ReplyByID(1); err != nil || r != nil {
		t.Fatal("deleted record", err)
	}
}

func TestDeclineVisit(t *testing.T) {
	for _, confirmed := range []bool{false, true} {
		t.Run(map[bool]string{false: "before first reminder", true: "after confirmation"}[confirmed], func(t *testing.T) {
			db, bot := testMenu(t)
			now := time.Now()
			start := now.AddDate(0, 3, 0)
			token, err := db.Invite("Антон", now)
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := db.Redeem(2, token, now); err != nil || !ok {
				t.Fatal(err)
			}
			links, err := db.Save(domain.Reply{Name: "Гость", Attendance: domain.Attending, Transfer: new("Да"), Drinks: []string{"Водка"}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = bot.Handle(7, 100, "/start claim_"+links.Telegram, now); err != nil {
				t.Fatal(err)
			}
			if confirmed {
				now = start.Add(-48 * time.Hour)
				if err = bot.Remind(t.Context(), now, &delivery{}); err != nil {
					t.Fatal(err)
				}
				if _, ok, err := bot.Confirm(7, 1, "yes", now); err != nil || !ok {
					t.Fatal(err)
				}
			}
			var seq int64
			click := func(action string) usecase.Message {
				t.Helper()
				seq++
				m, err := bot.Click(7, seq, action, now)
				if err != nil {
					t.Fatal(err)
				}
				return m
			}
			click("/edit_drinks")
			ask := findButton(t, click("/my"), "Не смогу прийти")
			m := click(ask)
			yes := findButton(t, m, "Да, не смогу прийти")
			click(findButton(t, m, "Отмена"))
			click(yes)
			if r, err := db.LatestReply(7); err != nil || r.Attendance != domain.Attending {
				t.Fatal(r, err)
			}
			yes = findButton(t, click(ask), "Да, не смогу прийти")
			if _, err = bot.Click(8, 77, yes, now); err != nil {
				t.Fatal(err)
			}
			click(yes)
			if alerts, err := db.PendingAlerts(); err != nil || len(alerts) != 2 {
				t.Fatal(alerts, err)
			}
			if r, err := db.LatestReply(7); err != nil || r.Attendance != domain.Declined || r.Confirmation != "no" || !r.Valid() {
				t.Fatal(r, err)
			}
			if chats, err := db.Load(); err != nil || chats[7].Step != "" || chats[7].Subscribed {
				t.Fatal(chats, err)
			}
			restart, err := usecase.NewBot(db, start, "", "")
			if err != nil {
				t.Fatal(err)
			}
			delivered := &delivery{}
			if err = restart.Remind(t.Context(), start.Add(-time.Hour), delivered); err != nil || len(delivered.ids) != 2 {
				t.Fatal(delivered.ids, err)
			}
			for _, id := range delivered.ids {
				if id != 1 && id != 2 {
					t.Fatal("reminder after refusal")
				}
			}
			click(yes)
			if alerts, err := db.PendingAlerts(); err != nil || len(alerts) != 0 {
				t.Fatal("duplicate notifications", alerts, err)
			}
		})
	}
}
