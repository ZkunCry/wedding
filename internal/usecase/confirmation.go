package usecase

import (
	"crypto/rand"
	"fmt"
	"reflect"
	"time"

	"wedding/internal/domain"
)

type confirmation struct {
	action   string
	expires  time.Time
	reply    *domain.Reply
	deleteID int64
	page     int
}

func (b *Bot) requestConfirmation(id int64, now time.Time, p confirmation) string {
	p.action = "confirm:" + rand.Text()
	p.expires = now.Add(5 * time.Minute)
	b.pending[id] = p
	return p.action
}

func (b *Bot) askDelete(id, number int64, page int, r *domain.Reply, now time.Time) Message {
	m := Message{Text: fmt.Sprintf("Удалить анкету №%d?\n\n%s\n\nОтменить удаление нельзя. Гостю и организаторам сообщение об отказе не придёт.", number, showReply(r))}
	action := b.requestConfirmation(id, now, confirmation{reply: r, deleteID: number, page: page})
	m.row(Button{"Да, удалить", action}, Button{"Отмена", fmt.Sprintf("/guest_%d_%d", number, page)})
	return m
}

func canDecline(r *domain.Reply) bool {
	return r != nil && r.Attendance != domain.Declined && r.Confirmation != "no"
}

func (b *Bot) askDecline(id int64, now time.Time) (Message, error) {
	r, err := b.store.LatestReply(id)
	if err != nil {
		return Message{}, err
	}
	if !now.Before(b.start) || !canDecline(r) {
		return b.personal(id, now)
	}
	m := Message{Text: "Сообщить, что вы не сможете прийти?\n\n" + r.Name + "\n\nМы предупредим организаторов и отключим напоминания. Сохраним только имя и отказ. Незавершённые изменения будут отменены."}
	action := b.requestConfirmation(id, now, confirmation{reply: r})
	m.row(Button{"Да, не смогу прийти", action}, Button{"Отмена", "/my"})
	return m, nil
}

func (b *Bot) applyConfirmation(id, updateID int64, action string, now time.Time) (Message, error) {
	p, ok := b.pending[id]
	stale := screen("Эта кнопка устарела. Откройте анкету заново.")
	if !ok || p.action != action || !now.Before(p.expires) {
		return stale, nil
	}
	delete(b.pending, id)
	if p.deleteID != 0 {
		role, err := b.store.Role(id)
		if err != nil || role != "admin" {
			return stale, err
		}
		removed, owner, err := b.store.DeleteReply(id, p.deleteID, p.reply)
		if err != nil || !removed {
			return stale, err
		}
		if owner != 0 {
			delete(b.chats, owner)
			delete(b.pending, owner)
		}
		m := Message{Text: fmt.Sprintf("Анкета №%d удалена.", p.deleteID)}
		m.row(Button{"К списку", fmt.Sprintf("/guests_%d", p.page)}, Button{"Статистика", "/stats"})
		m.row(home)
		return m, nil
	}
	r, err := b.store.LatestReply(id)
	if err != nil || !now.Before(b.start) || !canDecline(r) || !reflect.DeepEqual(r, p.reply) {
		return stale, err
	}
	c := b.chats[id]
	c.Step, c.EditField, c.Draft = "", "", domain.Reply{}
	c.Subscribed, c.UpdateID = false, updateID
	c.Last = Message{Text: "Спасибо, что предупредили! Сообщим организаторам. Если планы изменятся, участие можно вернуть в разделе «Моя анкета»."}
	c.Last.row(Button{"Моя анкета", "/my"}, home)
	reply := domain.Reply{Name: r.Name, Attendance: domain.Declined, Drinks: []string{}}
	return c.Last, b.save(id, c, &reply, "attendance")
}
