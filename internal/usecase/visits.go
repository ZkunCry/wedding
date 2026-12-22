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
	Name, Attendance string
}

type Visits interface {
	ReplyLink(int64, time.Time) (string, error)
	Claim(int64, string, time.Time, Chat) (bool, error)
	CurrentGuests() ([]Guest, error)
	SaveReminder(int64, Chat, int64) error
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
		if a.Attendance != domain.Declined {
			text = fmt.Sprintf("Изменение участия\n%s — %s\nАнкета /guest_%d", a.Name, a.Attendance, a.ReplyID)
		}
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

func (b *Bot) morning() time.Time {
	return time.Date(b.start.Year(), b.start.Month(), b.start.Day(), 10, 0, 0, 0, b.start.Location())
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
	week := !now.Before(b.start.AddDate(0, 0, -7))
	day := !now.Before(b.start.Add(-24 * time.Hour))
	morning := !now.Before(b.morning())
	var failed error
	for id, c := range b.chats {
		if !c.Subscribed || c.Notified {
			continue
		}
		guest, linked := byChat[id]
		unsure := linked && guest.Attendance == domain.Unsure
		if linked && (guest.Confirmation == "no" || guest.Attendance == domain.Declined || unsure && guest.Asked) {
			continue
		}
		ask := linked && guest.Confirmation == "" && (!guest.Asked || week && !c.WeekSent)
		linkReminder := !linked && !c.LinkReminderSent
		sendDayBefore := day && !c.DaySent
		if !morning && !sendDayBefore && !ask && !linkReminder {
			continue
		}
		title := "Напоминаем о нашей свадьбе!"
		switch {
		case morning:
			title = "Сегодня наша свадьба! Ждём вас к " + b.start.Format("15:04") + " по времени Сургута."
		case day:
			title = "Скоро встречаемся на нашей свадьбе!"
		case ask && guest.Asked:
			title = "Свадьба уже скоро! Мы ещё не получили ваше подтверждение."
		}
		msg := Message{Text: title + "\n\n" + b.info}
		if unsure {
			msg.Text = "Вы пока не решили, сможете ли прийти на нашу свадьбу. Подскажите, пожалуйста, изменились ли ваши планы?" + "\n\n" + b.info
			msg.row(Button{"Изменить решение", "/edit_attendance"}, Button{"Моя анкета", "/my"})
		} else if ask {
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
			// Don't ask again within a day of a late first request.
			c.WeekSent = !now.Before(b.start.AddDate(0, 0, -8))
		}
		c.LinkReminderSent = c.LinkReminderSent || linkReminder
		c.DaySent = day
		if morning {
			c.Notified, c.Subscribed = true, false
		}
		askedID := msg.VisitID
		if unsure {
			askedID = guest.ID
		}
		if err := b.store.SaveReminder(id, c, askedID); err != nil {
			return err
		}
		b.chats[id] = c
	}
	return errors.Join(alertsErr, failed)
}
