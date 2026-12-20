package usecase

import (
	"context"
	"errors"
	"fmt"
	"time"

	"wedding/internal/domain"
)

type Guest struct {
	ID, ChatID int64
	Asked      bool
	domain.Reply
}

type Alert struct {
	ReplyID, StaffID int64
	Name             string
}

type Visits interface {
	ReplyLink(int64, time.Time) (string, error)
	Claim(int64, string, time.Time, Chat) (bool, error)
	CurrentGuests() ([]Guest, error)
	MarkAsked(int64) error
	Confirm(int64, int64, string) (bool, error)
	PendingAlerts() ([]Alert, error)
	AlertSent(Alert) error
}

func (b *Bot) Confirm(chatID, replyID int64, decision string, now time.Time) (string, bool, error) {
	if now.Before(b.start.AddDate(0, -1, 0)) || !now.Before(b.start) || (decision != "yes" && decision != "no") {
		return "Подтверждение сейчас недоступно.", false, nil
	}
	changed, err := b.store.Confirm(chatID, replyID, decision)
	if err != nil {
		return "", false, err
	}
	if !changed {
		return "Ответ уже принят или анкета устарела. Проверить — /my.", false, nil
	}
	if decision == "no" {
		return "Спасибо, что предупредили! Сообщим организаторам.", true, nil
	}
	return "Спасибо, визит подтверждён! До встречи на свадьбе.", true, nil
}

func (b *Bot) SendAlerts(ctx context.Context, sender Messenger) error {
	alerts, err := b.store.PendingAlerts()
	if err != nil {
		return err
	}
	var failed error
	for _, a := range alerts {
		text := fmt.Sprintf("Отказ от участия\n%s больше не сможет прийти на свадьбу.\nАнкета /guest_%d", a.Name, a.ReplyID)
		m := Message{Text: text}
		m.row(Button{"Открыть анкету", fmt.Sprintf("/guest_%d", a.ReplyID)}, Button{"Статистика", "/stats"})
		if err := sender.Send(ctx, a.StaffID, m); err != nil {
			failed = err
			continue
		}
		if err := b.store.AlertSent(a); err != nil {
			return err
		}
	}
	return failed
}

func (b *Bot) Remind(ctx context.Context, now time.Time, sender Messenger) error {
	alertsErr := b.SendAlerts(ctx, sender)
	if now.Before(b.start.AddDate(0, -1, 0)) || !now.Before(b.start) {
		return alertsErr
	}
	guests, err := b.store.CurrentGuests()
	if err != nil {
		return errors.Join(alertsErr, err)
	}
	byChat := make(map[int64]Guest)
	for _, g := range guests {
		if g.ChatID != 0 {
			byChat[g.ChatID] = g
		}
	}
	day := !now.Before(b.start.Add(-24 * time.Hour))
	var failed error
	for id, c := range b.chats {
		if !c.Subscribed || c.Notified {
			continue
		}
		guest, linked := byChat[id]
		if linked && (guest.Confirmation == "no" || guest.Attendance != domain.Attending) {
			continue
		}
		ask := linked && !guest.Asked
		linkReminder := !linked && !c.LinkReminderSent
		if !day && !ask && !linkReminder {
			continue
		}
		msg := Message{Text: "Напоминаем о нашей свадьбе!\n" + b.info}
		if ask {
			msg.VisitID = guest.ID
			msg.Text += "\n\nВаша анкета\n" + showReply(&guest.Reply) + "\n\nВы подтверждаете свой визит?"
		} else if linkReminder {
			msg.Text += "\n\nК этому чату пока не привязана анкета. Если вы уже ответили, попросите у молодожёнов личную ссылку для подтверждения визита. Заполнить анкету впервые — /rsvp."
			msg.row(Button{"Заполнить анкету", "/rsvp"}, home)
		} else {
			msg.row(Button{"Моя анкета", "/my"}, home)
		}
		if err := sender.Send(ctx, id, msg); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failed = err
			continue
		}
		if ask {
			if err := b.store.MarkAsked(guest.ID); err != nil {
				return err
			}
		}
		if linkReminder {
			c.LinkReminderSent = true
		}
		if day {
			c.Notified, c.Subscribed = true, false
		}
		if day || linkReminder {
			if err := b.save(id, c, nil); err != nil {
				return err
			}
		}
	}
	return errors.Join(alertsErr, failed)
}
