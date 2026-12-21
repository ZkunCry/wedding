package usecase

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"wedding/internal/domain"
)

type Summary struct {
	ID               int64
	Name, Attendance string
	Confirmation     string
}

type Organizer struct {
	ID   int64
	Name string
}

type Directory interface {
	Role(int64) (string, error)
	Invite(name string, now time.Time) (string, error)
	Redeem(id int64, token string, now time.Time) (bool, error)
	Organizers() ([]Organizer, error)
	Revoke(int64) error
	List(offset, limit int) ([]Summary, int, error)
	ReplyByID(int64) (*domain.Reply, error)
	DeleteReply(adminID, replyID int64, expected *domain.Reply) (bool, int64, error)
}

func attendanceLabel(answer, decision string) string {
	switch decision {
	case "yes":
		return "Визит подтверждён"
	case "no":
		return "Не придёт, планы поменялись"
	default:
		return answer
	}
}

func showReply(r *domain.Reply) string {
	if r == nil {
		return "Анкета не найдена."
	}
	text := "Имя: " + r.Name + "\nУчастие: " + attendanceLabel(r.Attendance, r.Confirmation)
	if r.Attendance != domain.Attending {
		return text
	}
	if r.Transfer != nil {
		text += "\nТрансфер: " + *r.Transfer
	}
	drinks := strings.Join(r.Drinks, ", ")
	if drinks == "" {
		drinks = "не выбраны"
	}
	text += "\nНапитки: " + drinks
	if r.Allergies != nil {
		text += "\nАллергии и непереносимость: " + *r.Allergies
	}
	if r.Wishes != "" {
		text += "\nПожелания: " + r.Wishes
	}
	return text
}

func (b *Bot) command(id int64, text string, now time.Time) (Message, bool, error) {
	switch text {
	case "/decline":
		m, err := b.askDecline(id, now)
		return m, true, err
	case "/my", "Моя анкета", "/start my":
		m, err := b.personal(id, now)
		return m, true, err
	case "/settings":
		m, err := b.settings(id, now)
		return m, true, err
	case "/info":
		return screen(b.info), true, nil
	case "/start menu", "Меню":
		text = "/menu"
	case "/start admin":
		text = "/admin"
	case "Все анкеты":
		text = "/guests"
	case "Статистика", "/start stats":
		text = "/stats"
	}
	if token, ok := strings.CutPrefix(text, "/start join_"); ok {
		accepted, err := b.store.Redeem(id, token, now)
		if err != nil {
			return Message{}, true, err
		}
		if !accepted {
			return screen("Ссылка недействительна или уже использована. Если вы зарегистрированы, откройте меню."), true, nil
		}
		text = "/admin"
	}
	if !strings.HasPrefix(text, "/") {
		return Message{}, false, nil
	}
	cmd, arg, _ := strings.Cut(text, " ")
	if base, params, ok := strings.Cut(cmd, "_"); ok {
		cmd, arg = base, params
	}
	switch cmd {
	case "/start":
		if text != "/start" {
			return Message{}, false, nil
		}
	case "/menu", "/help", "/admin", "/guests", "/guest", "/invite", "/organizers", "/remove", "/revoke", "/stats", "/link", "/delete":
	default:
		return Message{}, false, nil
	}
	role, err := b.store.Role(id)
	if err != nil {
		return Message{}, true, err
	}
	if cmd == "/menu" || cmd == "/help" {
		return b.menu(id, role, cmd == "/help", now), true, nil
	}
	if role != "admin" && role != "organizer" {
		if cmd == "/start" {
			return Message{}, false, nil
		}
		return screen("Доступ только для организаторов."), true, nil
	}
	switch cmd {
	case "/admin", "/start":
		return b.menu(id, role, false, now), true, nil
	case "/stats":
		report, err := b.stats()
		m := Message{Text: report}
		m.row(Button{"Обновить", "/stats"}, Button{"Все анкеты", "/guests"})
		m.row(home)
		return m, true, err
	case "/guests":
		m, err := b.guestPage(pageNumber(arg))
		return m, true, err
	case "/guest", "/delete":
		if cmd == "/delete" && role != "admin" {
			return screen("Удалять анкеты может только администратор."), true, nil
		}
		num, page, _ := strings.Cut(arg, "_")
		number, _ := strconv.ParseInt(num, 10, 64)
		r, err := b.store.ReplyByID(number)
		if cmd == "/delete" && r != nil {
			return b.askDelete(id, number, pageNumber(page), r, now), true, nil
		}
		m := Message{Text: fmt.Sprintf("Анкета №%d\n\n%s", number, showReply(r))}
		if r != nil && !r.Linked && r.Attendance == domain.Attending && role == "admin" {
			m.Text += "\n\nАнкета пока не привязана к Telegram. Создайте личную ссылку и передайте её гостю. Новая ссылка отменит предыдущую."
			m.row(Button{"Создать ссылку для гостя", fmt.Sprintf("/link_%d", number)})
		}
		if r != nil && role == "admin" {
			m.row(Button{"Удалить анкету", fmt.Sprintf("/delete_%d_%d", number, pageNumber(page))})
		}
		m.row(Button{"К списку", fmt.Sprintf("/guests_%d", pageNumber(page))}, home)
		return m, true, err
	}
	if role != "admin" {
		return screen("Управлять доступом может только администратор."), true, nil
	}
	switch cmd {
	case "/link":
		number, _ := strconv.ParseInt(arg, 10, 64)
		token, err := b.store.ReplyLink(number, now)
		if err != nil {
			return Message{}, true, err
		}
		if token == "" {
			return screen("Нет подходящей анкеты без привязки."), true, nil
		}
		link := "https://t.me/" + b.username + "?start=claim_" + token
		m := linkScreen(fmt.Sprintf("Личная ссылка на анкету №%d. Действует 24 часа. Передайте только этому гостю, чтобы он получил напоминания и доступ к ответам.", number), link)
		return m, true, nil
	case "/invite":
		name := strings.Join(strings.Fields(arg), " ")
		if !domain.TextOK(name, 60) {
			b.inviting = id
			m := Message{Text: "Напишите имя организатора одним сообщением, например «Антон». До 60 символов. Я создам личную ссылку для доступа ко всем анкетам. Повторное приглашение на то же имя отменит старую ссылку."}
			m.row(Button{"Отменить", "/menu"})
			return m, true, nil
		}
		token, err := b.store.Invite(name, now)
		if err != nil {
			return Message{}, true, err
		}
		link := "https://t.me/" + b.username + "?start=join_" + token
		m := linkScreen("Одноразовая ссылка для организатора «"+name+"». Действует 30 минут. Передайте её лично. Получатель сможет читать все анкеты.", link)
		return m, true, nil
	case "/revoke":
		number, err := strconv.ParseInt(arg, 10, 64)
		if err != nil || number <= 0 {
			return screen("Выберите организатора в списке."), true, nil
		}
		err = b.store.Revoke(number)
		m := Message{Text: "Доступ организатора отключён.", Buttons: [][]Button{{{"Организаторы", "/organizers"}, home}}}
		return m, true, err
	default:
		m, err := b.organizers(cmd, arg)
		return m, true, err
	}
}

func (b *Bot) organizers(cmd, arg string) (Message, error) {
	people, err := b.store.Organizers()
	if err != nil {
		return Message{}, err
	}
	m := Message{Text: "Организаторы могут смотреть анкеты и статистику, а также получают уведомления об отказах. Выберите имя для управления доступом."}
	if len(people) == 0 {
		m.Text = "Организаторов пока нет. Нажмите «Пригласить» и напишите имя организатора."
	}
	for _, p := range people {
		id := strconv.FormatInt(p.ID, 10)
		if cmd == "/remove" && id == arg {
			confirm := Message{Text: fmt.Sprintf("Отозвать доступ у %s (Telegram ID %d)? Уже полученные сообщения останутся у адресата.", p.Name, p.ID)}
			confirm.row(Button{"Да, отозвать", "/revoke_" + id}, Button{"Отмена", "/organizers"})
			return confirm, nil
		}
		m.row(Button{p.Name + " · " + id, "/remove_" + id})
	}
	m.row(Button{"Пригласить", "/invite"}, home)
	return m, nil
}

func pageNumber(value string) int {
	page, err := strconv.Atoi(value)
	if err != nil || page < 1 || page > 1000000 {
		return 1
	}
	return page
}

func (b *Bot) guestPage(page int) (Message, error) {
	const size = 10
	rows, total, err := b.store.List((page-1)*size, size)
	if err != nil {
		return Message{}, err
	}
	if len(rows) == 0 {
		if page == 1 {
			return screen("Пока нет заполненных анкет."), nil
		}
		return Message{Text: "На этой странице нет анкет.", Buttons: [][]Button{{{"К началу списка", "/guests"}, home}}}, nil
	}
	m := Message{Text: fmt.Sprintf("Анкет: %d · Страница %d из %d\n\nНажмите на имя, чтобы открыть ответы. Новые анкеты идут первыми.", total, page, (total+size-1)/size)}
	for _, r := range rows {
		name := strings.Join(strings.Fields(r.Name), " ")
		status := r.Attendance
		switch {
		case r.Confirmation == "no":
			status = "Отказ"
		case r.Confirmation == "yes":
			status = "Подтверждено"
		case r.Attendance == domain.Declined:
			status = "Не придёт"
		case r.Attendance == "Пока не знаю":
			status = "Под вопросом"
		case r.Attendance == domain.Attending:
			status = "Придёт"
		}
		m.row(Button{fmt.Sprintf("№%d · %s · %s", r.ID, name, status), fmt.Sprintf("/guest_%d_%d", r.ID, page)})
	}
	var pages []Button
	if page > 1 {
		pages = append(pages, Button{"← Назад", fmt.Sprintf("/guests_%d", page-1)})
	}
	if page*size < total {
		pages = append(pages, Button{"Далее →", fmt.Sprintf("/guests_%d", page+1)})
	}
	if len(pages) > 0 {
		m.row(pages...)
	}
	m.row(Button{"Статистика", "/stats"}, home)
	return m, nil
}
