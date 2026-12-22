package usecase

import (
	"context"
	"slices"
	"strings"
	"time"

	"wedding/internal/domain"
)

const (
	done = "Готово"
	skip = "Пропустить"
)

type Message struct {
	Text    string
	Options []string
	Buttons [][]Button
	VisitID int64
}

type Chat struct {
	Step             string
	EditField        string
	Draft            domain.Reply
	Subscribed       bool
	LinkReminderSent bool
	WeekSent         bool
	DaySent          bool
	Notified         bool
	UpdateID         int64
	Last             Message
}

type Conversations interface {
	Load() (map[int64]Chat, error)
	SaveChat(int64, Chat, *domain.Reply, string) error
	LatestReply(int64) (*domain.Reply, error)
	Directory
	Visits
}

type Messenger interface {
	Send(context.Context, int64, Message) error
}

type Bot struct {
	store    Conversations
	username string
	chats    map[int64]Chat
	start    time.Time
	info     string
	inviting int64
	pending  map[int64]confirmation
}

func NewBot(store Conversations, start time.Time, info, username string) (*Bot, error) {
	chats, err := store.Load()
	if err != nil {
		return nil, err
	}
	return &Bot{store: store, chats: chats, start: start, info: info, username: username, pending: make(map[int64]confirmation)}, nil
}

func (b *Bot) save(id int64, c Chat, reply *domain.Reply, editField string) error {
	if err := b.store.SaveChat(id, c, reply, editField); err != nil {
		return err
	}
	b.chats[id] = c
	return nil
}

// Handle runs serially with Remind. Telegram can redeliver the last unconfirmed update.
func (b *Bot) Handle(id, updateID int64, text string, now time.Time) (Message, error) {
	delete(b.pending, id)
	text = strings.TrimSpace(text)
	c := b.chats[id]
	if c.UpdateID == updateID && c.Last.Text != "" {
		return c.Last, nil
	}
	if b.inviting == id && id > 0 {
		b.inviting = 0
		if !strings.HasPrefix(text, "/") {
			text = "/invite " + text
		} else if text == "/cancel" {
			return screen("Приглашение отменено."), nil
		}
	}
	if token, ok := strings.CutPrefix(text, "/start claim_"); ok && now.Before(b.start) {
		c.Subscribed = !c.Notified
		c.Step, c.EditField, c.Draft = "", "", domain.Reply{}
		c.UpdateID = updateID
		c.Last = Message{Text: "Анкета привязана к этому чату. Изменить решение можно в разделе «Моя анкета». Если вы пока не решили, напомним за месяц. При отказе напоминаний не будет.", Buttons: [][]Button{{{"Моя анкета", "/my"}, home}}}
		saved, err := b.store.Claim(id, token, now, c)
		if err != nil {
			return Message{}, err
		}
		if !saved {
			return Message{Text: "Ссылка недействительна или в этом чате уже есть анкета. Для другого гостя откройте ссылку в его личном чате.", Buttons: [][]Button{{{"Моя анкета", "/my"}, home}}}, nil
		}
		b.chats[id] = c
		return c.Last, nil
	}
	if msg, handled, err := b.command(id, text, now); handled {
		return msg, err
	}
	if text == "/edit" || strings.HasPrefix(text, "/edit_") {
		return b.beginEdit(id, updateID, text, now)
	}
	answer, complete := b.advance(&c, text, now)
	var submitted *domain.Reply
	var edited string
	if complete {
		if !c.Draft.Valid() {
			return Message{}, ErrInvalid
		}
		answered := c.Draft
		submitted = &answered
		edited = c.EditField
		if edited == "" || edited == "joining" || edited == "attendance" && c.Draft.Attendance != domain.Attending {
			c.Subscribed = c.Draft.Attendance != domain.Declined && !c.Notified
		}
		c.Step, c.EditField, c.Draft = "", "", domain.Reply{}
		answer.Text = "Спасибо! Ваш ответ сохранён."
		if edited != "" {
			answer.Text = "Изменения сохранены."
			answer.row(Button{"Изменить ещё один ответ", "/edit"})
		}
		answer.row(Button{"Моя анкета", "/my"}, Button{"Напоминания", "/settings"})
		switch answered.Attendance {
		case domain.Unsure:
			if now.Before(b.start.AddDate(0, -1, 0)) {
				answer.Text += " Будем благодарны, если вы сообщите нам о своём решении до 10 июня 2027 года."
			} else {
				answer.Text += " Сообщите нам, пожалуйста, когда определитесь."
			}
			if c.Subscribed && now.Before(b.start.AddDate(0, -1, 0)) {
				answer.Text += " За месяц до свадьбы один раз напомним об ответе."
			}
		case domain.Declined:
			answer.Text += " Нам будет вас не хватать. Если планы изменятся, будем очень рады вас видеть! 🤍"
		case domain.Attending:
			if c.Subscribed && edited == "" {
				answer.Text += " " + b.reminderStatus(now)
			}
		}
	}
	c.UpdateID = updateID
	if c.Step != "" && now.Before(b.start) && text != "/remind" && text != "/start remind" && text != "/mute" {
		answer = surveyScreen(answer, c)
	} else {
		answer.row(home)
	}
	c.Last = answer
	return answer, b.save(id, c, submitted, edited)
}

func (b *Bot) reminderStatus(now time.Time) string {
	if !now.Before(b.morning()) {
		return "Напоминание придёт в ближайшее время. Отключить — /stop."
	}
	if !now.Before(b.start.Add(-24 * time.Hour)) {
		return "В день свадьбы в 10:00 по Сургуту пришлю программу и адрес. Отключить — /stop."
	}
	if !now.Before(b.start.AddDate(0, -1, 0)) {
		return "Если визит ещё не подтверждён, проверьте сообщения бота. Напомню о свадьбе за сутки и в день свадьбы в 10:00 по Сургуту. Отключить — /stop."
	}
	return "За месяц попрошу подтвердить визит по привязанной анкете. Если ответа не будет, спрошу ещё раз за неделю. Напомню о свадьбе за сутки и в день свадьбы в 10:00 по Сургуту. Отключить — /stop."
}

func (b *Bot) advance(c *Chat, text string, now time.Time) (Message, bool) {
	if text == "/stop" || text == "/cancel" {
		c.Step, c.EditField, c.Draft = "", "", domain.Reply{}
		if text == "/stop" {
			c.Subscribed = false
			return Message{Text: "Напоминания отключены. Запустить анкету — /start."}, false
		}
		return Message{Text: "Заполнение отменено. Сохранённые ответы остались без изменений."}, false
	}
	if !now.Before(b.start) {
		return Message{Text: b.info}, false
	}
	switch text {
	case "/back", "/continue":
		if c.Step == "" {
			return Message{Text: "Нет незавершённой анкеты."}, false
		}
		if text == "/back" && canGoBack(*c) {
			previous(c)
		}
		return prompt(*c), false
	case "/start", "/start rsvp", "/rsvp":
		c.Step, c.EditField, c.Draft = "name", "", domain.Reply{Drinks: []string{}}
		return Message{Text: b.info + "\n\nЧтобы заполнить анкету, напишите имя и фамилию одним сообщением. Если уже отвечали, откройте «Моя анкета».", Buttons: [][]Button{{{"Моя анкета", "/my"}, {"Напоминания", "/settings"}}, {{"Помощь", "/help"}}}}, false
	case "/mute":
		c.Subscribed = false
		return Message{Text: "Напоминания отключены.", Buttons: [][]Button{{{"Включить снова", "/remind"}}}}, false
	case "/start remind", "/remind":
		if c.Notified {
			return Message{Text: b.info}, false
		}
		c.Subscribed = true
		return Message{Text: "Напоминания включены. " + b.reminderStatus(now), Buttons: [][]Button{{{"Напоминания", "/settings"}}}}, false
	}
	if text == "" || strings.HasPrefix(text, "/") || c.Step == "" {
		if c.Step != "" {
			return prompt(*c), false
		}
		return Message{Text: "Выберите действие в меню или откройте подсказки.", Buttons: [][]Button{{{"Помощь", "/help"}}}}, false
	}
	step := c.Step
	switch step {
	case "name":
		if domain.TextOK(text, 100) {
			c.Draft.Name = text
			c.Step = "attendance"
		}
	case "attendance":
		if slices.Contains(domain.Attendance, text) {
			c.Draft.Attendance = text
			if text != domain.Attending {
				c.Draft = domain.Reply{Name: c.Draft.Name, Attendance: text, Drinks: []string{}}
				return Message{}, true
			}
			if c.EditField == "attendance" || c.EditField == "joining" && c.Draft.Transfer != nil {
				return Message{}, true
			}
			c.Step = "transfer"
		}
	case "transfer":
		if slices.Contains(domain.YesNo, text) {
			c.Draft.Transfer = &text
			c.Step = "drinks"
		}
	case "drinks":
		switch {
		case text == done:
			c.Step = "allergies"
		case text == domain.Sober:
			c.Draft.Drinks = []string{text}
			c.Step = "allergies"
		case slices.Contains(domain.Drinks, text):
			drinks := slices.Clone(c.Draft.Drinks)
			if slices.Contains(drinks, domain.Sober) {
				drinks = []string{}
			}
			if i := slices.Index(drinks, text); i >= 0 {
				drinks = slices.Delete(drinks, i, i+1)
			} else {
				drinks = append(drinks, text)
			}
			c.Draft.Drinks = drinks
		}
	case "allergies":
		if text == "Да" {
			c.Step = "products"
		}
		if text == "Нет" {
			c.Draft.Allergies = &text
			c.Step = "wishes"
		}
	case "products":
		if domain.TextOK(text, 1000) {
			c.Draft.Allergies = &text
			c.Step = "wishes"
		}
	case "wishes":
		if domain.TextOK(text, 1000) {
			if c.EditField == "wishes" && text == "Убрать пожелания" {
				c.Draft.Wishes = ""
			} else if text != skip {
				c.Draft.Wishes = text
			}
			return Message{}, true
		}
	}
	if c.EditField != "" && c.EditField != "joining" && step != c.Step && c.Step != "products" {
		return Message{}, true
	}
	return prompt(*c), false
}

func prompt(c Chat) Message {
	switch c.Step {
	case "name":
		return Message{Text: "Укажите имя и фамилию, до 100 символов."}
	case "attendance":
		if c.EditField == "attendance" && c.Draft.Attendance == domain.Attending {
			return Message{Text: "Придёте ли вы на праздник? Если выберете отказ или «Пока не знаю», ответы о трансфере, напитках, аллергиях и пожеланиях будут удалены.", Options: domain.Attendance}
		}
		return Message{Text: "Придёте ли вы на праздник?\n\nЕсли пока не уверены или не сможете прийти, сохраним ваш ответ сразу. Позже его можно изменить.", Options: domain.Attendance}
	case "transfer":
		return Message{Text: "Понадобится ли вам трансфер?", Options: domain.YesNo}
	case "drinks":
		question := "Какие напитки вы предпочитаете? Выберите варианты по одному и нажмите «Готово». Повторное нажатие снимает выбор."
		if len(c.Draft.Drinks) > 0 {
			question += "\nВыбрано: " + strings.Join(c.Draft.Drinks, ", ")
		}
		return Message{Text: question, Options: append(slices.Clone(domain.Drinks), done)}
	case "allergies":
		return Message{Text: "Есть ли у вас пищевая аллергия или непереносимость продуктов?", Options: domain.YesNo}
	case "products":
		return Message{Text: "Какие продукты нужно исключить? Напишите их одним сообщением, например «орехи, молоко». До 1000 символов."}
	default:
		if c.EditField == "wishes" {
			return Message{Text: "Напишите новые пожелания одним сообщением до 1000 символов или удалите прежние.", Options: []string{"Убрать пожелания"}}
		}
		return Message{Text: "Последний шаг. Напишите пожелания одним сообщением до 1000 символов или нажмите «Пропустить». После этого сохраним анкету.", Options: []string{skip}}
	}
}
