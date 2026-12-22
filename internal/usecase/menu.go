package usecase

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"wedding/internal/domain"
)

type Button struct {
	Label  string
	Action string
}

func (m *Message) row(buttons ...Button) {
	m.Buttons = append(m.Buttons, buttons)
}

var home = Button{"Главное меню", "/menu"}

func screen(text string) Message {
	return Message{Text: text, Buttons: [][]Button{{home}}}
}

func linkScreen(text, link string) Message {
	m := Message{Text: text + "\n\n" + link}
	m.row(Button{"Скопировать ссылку", link})
	m.row(home)
	return m
}

func (b *Bot) menu(id int64, role string, help bool, now time.Time) Message {
	m := Message{Text: "Меню гостя"}
	if role == "admin" || role == "organizer" {
		m.Text = "Меню организатора"
		if role == "admin" {
			m.Text = "Меню администратора"
		}
		m.row(Button{"Все анкеты", "/guests"}, Button{"Статистика", "/stats"})
		if role == "admin" {
			m.row(Button{"Организаторы", "/organizers"}, Button{"Пригласить", "/invite"})
		}
	}
	if help {
		m.Text += "\n\nОткройте «Моя анкета» и нажмите «Изменить ответ», чтобы обновить одно поле. Если планы изменились, нажмите «Не смогу прийти» или отправьте /decline. Это можно сделать до начала свадьбы, даже после подтверждения визита.\n\nВ «Напоминаниях» можно включить или отключить сообщения. Для подтверждения визита привяжите анкету с сайта по личной ссылке или заполните её в боте."
		if role == "admin" || role == "organizer" {
			m.Text += "\n\nВ разделе «Все анкеты» нажмите на имя гостя. В статистике учитывается последняя анкета каждого чата и каждая непривязанная анкета."
		}
		if role == "admin" {
			m.Text += "\n\nВ карточке гостя без привязки можно создать личную ссылку. Для удаления ошибочной записи нажмите «Удалить анкету» и подтвердите выбор. Для выдачи доступа к анкетам нажмите «Пригласить». Отозвать доступ можно в разделе «Организаторы»."
		}
		m.Text += "\n\nВернуться в меню в любой момент — /menu."
	} else {
		m.Text += "\n\nВыберите действие. Кнопка «Помощь» подскажет, с чего начать."
	}
	if b.chats[id].Step != "" && now.Before(b.start) {
		m.row(Button{"Продолжить анкету", "/continue"})
	}
	m.row(Button{"Моя анкета", "/my"}, Button{"Напоминания", "/settings"})
	if b.chats[id].Step == "" && now.Before(b.start) {
		m.row(Button{"Заполнить анкету", "/rsvp"})
	}
	m.row(Button{"Программа и адрес", "/info"})
	if help {
		m.row(home)
	} else {
		m.row(Button{"Помощь", "/help"})
	}
	return m
}

func (b *Bot) settings(id int64, now time.Time) (Message, error) {
	c := b.chats[id]
	if !now.Before(b.start) || c.Notified {
		return screen("Рассылка напоминаний завершена."), nil
	}
	r, err := b.store.LatestReply(id)
	if err != nil {
		return Message{}, err
	}
	if r != nil && (r.Attendance == domain.Declined || r.Confirmation == "no") {
		return Message{Text: "По вашей анкете визит не запланирован. Если планы изменились, обновите ответы.", Buttons: [][]Button{{{"Моя анкета", "/my"}}, {home}}}, nil
	}
	m := Message{Text: "Напоминания отключены."}
	if c.Subscribed {
		m.Text = "Напоминания включены."
		m.row(Button{"Отключить напоминания", "/mute"})
	} else {
		m.row(Button{"Включить напоминания", "/remind"})
	}
	if r != nil && r.Attendance == domain.Unsure {
		m.Text += "\n\nЕсли вы пока не решили, за месяц до свадьбы один раз попросим уточнить планы."
		m.row(Button{"Изменить решение", "/edit_attendance"}, home)
		return m, nil
	}
	m.Text += "\n\nДля подписчиков — напоминания за месяц, за сутки и в день свадьбы в 10:00 по Сургуту."
	if r == nil {
		m.Text += "\n\nЧтобы получить запрос на подтверждение визита, откройте личную ссылку после заполнения анкеты на сайте или заполните анкету здесь."
	} else if r.Confirmation == "yes" {
		m.Text += "\n\nВы уже подтвердили визит."
	} else {
		m.Text += "\n\nЗа месяц можно подтвердить визит или сообщить об отказе. Если ответа не будет, спросим ещё раз за неделю."
	}
	m.row(Button{"Моя анкета", "/my"}, home)
	return m, nil
}

func (b *Bot) personal(id int64, now time.Time) (Message, error) {
	r, err := b.store.LatestReply(id)
	if err != nil {
		return Message{}, err
	}
	m := Message{Text: "В этом чате пока нет сохранённой анкеты. Если вы уже ответили на сайте, откройте личную ссылку из формы или попросите её у молодожёнов."}
	label := "Заполнить анкету"
	if r != nil {
		m.Text = "Ваша последняя анкета\n\n" + showReply(r)
		label = "Заполнить заново"
	}
	if now.Before(b.start) {
		if r != nil && !hasDraft(b.chats[id]) {
			m.row(Button{"Изменить ответ", "/edit"})
		}
		if canDecline(r) {
			m.row(Button{"Не смогу прийти", "/decline"})
		}
		if c := b.chats[id]; hasDraft(c) {
			m.row(Button{"Продолжить заполнение", "/continue"})
		} else {
			m.row(Button{label, "/rsvp"})
		}
		m.row(Button{"Напоминания", "/settings"})
	}
	m.row(home)
	return m, nil
}

func hasDraft(c Chat) bool {
	return c.Step != "" && !(c.Step == "name" && c.Draft.Name == "" && c.EditField == "")
}

func (b *Bot) beginEdit(id, updateID int64, action string, now time.Time) (Message, error) {
	c := b.chats[id]
	if !now.Before(b.start) || hasDraft(c) {
		return b.personal(id, now)
	}
	r, err := b.store.LatestReply(id)
	if err != nil {
		return Message{}, err
	}
	if r == nil {
		return screen("В этом чате пока нет сохранённой анкеты."), nil
	}
	m := Message{Text: "Что изменить?\n\n" + showReply(r)}
	fields := []Button{{"Имя и фамилия", "/edit_name"}, {"Участие", "/edit_attendance"}}
	if r.Attendance == domain.Attending && r.Confirmation != "no" {
		fields = append(fields, Button{"Трансфер", "/edit_transfer"}, Button{"Напитки", "/edit_drinks"}, Button{"Аллергии и непереносимость", "/edit_allergies"}, Button{"Пожелания", "/edit_wishes"})
	}
	for _, button := range fields {
		if button.Action == action {
			field := strings.TrimPrefix(action, "/edit_")
			c.Step, c.EditField, c.Draft, c.UpdateID = field, field, *r, updateID
			if field == "attendance" && (r.Attendance != domain.Attending || r.Confirmation == "no") {
				c.EditField = "joining"
			}
			c.Last = surveyScreen(prompt(c), c)
			return c.Last, b.save(id, c, nil, "")
		}
		m.row(button)
	}
	m.row(Button{"К анкете", "/my"}, home)
	return m, nil
}

func canGoBack(c Chat) bool {
	return c.Step != "name" && c.Step != c.EditField && !(c.Step == "attendance" && c.EditField == "joining")
}

func surveyScreen(m Message, c Chat) Message {
	for i, choice := range m.Options {
		m.row(Button{choice, fmt.Sprintf("answer:%d:%d", c.UpdateID, i)})
	}
	m.Options = nil
	controls := []Button{}
	if canGoBack(c) {
		controls = append(controls, Button{"Назад", fmt.Sprintf("answer:%d:back", c.UpdateID)})
	}
	controls = append(controls, Button{"Отменить", fmt.Sprintf("answer:%d:cancel", c.UpdateID)})
	m.row(controls...)
	m.row(home)
	return m
}

func previous(c *Chat) {
	switch c.Step {
	case "attendance":
		c.Step = "name"
	case "transfer":
		if c.EditField == "joining" {
			c.Draft.Transfer = nil
		}
		c.Step = "attendance"
	case "drinks":
		c.Step = "transfer"
	case "allergies":
		c.Step = "drinks"
		if len(c.Draft.Drinks) == 1 && c.Draft.Drinks[0] == domain.Sober {
			c.Draft.Drinks = []string{}
		}
	case "products":
		c.Step = "allergies"
	case "wishes":
		c.Step = "allergies"
		if c.Draft.Allergies != nil && *c.Draft.Allergies != "Нет" {
			c.Step = "products"
		}
	}
}

var navigation = regexp.MustCompile(`^/(menu|help|my|decline|edit(_[a-z]+)?|settings|mute|remind|info|rsvp|continue|guests(_[0-9]+)?|(guest|delete)_[0-9]+(_[0-9]+)?|stats|organizers|invite|remove_[0-9]+|revoke_[0-9]+|link_[0-9]+)$`)

func (b *Bot) Click(id, updateID int64, action string, now time.Time) (Message, error) {
	if strings.HasPrefix(action, "confirm:") {
		return b.applyConfirmation(id, updateID, action, now)
	}
	if b.inviting == id {
		b.inviting = 0
	}
	if navigation.MatchString(action) {
		if action == "/rsvp" && b.chats[id].Step != "" {
			action = "/continue"
		}
		return b.Handle(id, updateID, action, now)
	}
	c := b.chats[id]
	if c.UpdateID == updateID && c.Last.Text != "" {
		return c.Last, nil
	}
	value, ok := strings.CutPrefix(action, fmt.Sprintf("answer:%d:", c.UpdateID))
	if ok && c.Step != "" && now.Before(b.start) {
		switch value {
		case "back":
			return b.Handle(id, updateID, "/back", now)
		case "cancel":
			return b.Handle(id, updateID, "/cancel", now)
		}
		choices := prompt(c).Options
		if i, err := strconv.Atoi(value); err == nil && i >= 0 && i < len(choices) {
			return b.Handle(id, updateID, choices[i], now)
		}
	}
	m := screen("Эта кнопка устарела. Откройте актуальное меню.")
	if c.Step != "" && now.Before(b.start) {
		m.row(Button{"Продолжить анкету", "/continue"})
	}
	return m, nil
}
