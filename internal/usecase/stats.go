package usecase

import (
	"fmt"
	"strings"

	"wedding/internal/domain"
)

func (b *Bot) stats() (string, error) {
	guests, err := b.store.CurrentGuests()
	if err != nil {
		return "", err
	}
	var expected, declined, unsure, confirmed, changed, pending, unlinked int
	var allergy, none, unknown, wishes, empty int
	drinks, transfer := map[string]int{}, map[string]int{}
	for _, g := range guests {
		switch g.Attendance {
		case "Пока не знаю":
			unsure++
			continue
		case domain.Attending:
		default:
			declined++
			continue
		}
		if g.Confirmation == "no" {
			changed++
			continue
		}
		expected++
		switch {
		case g.Confirmation == "yes":
			confirmed++
		case g.Asked:
			pending++
		case g.ChatID == 0:
			unlinked++
		}
		if g.Transfer != nil {
			transfer[*g.Transfer]++
		}
		if len(g.Drinks) == 0 {
			empty++
		}
		for _, drink := range g.Drinks {
			drinks[drink]++
		}
		switch {
		case g.Allergies == nil:
			unknown++
		case strings.EqualFold(strings.TrimSpace(*g.Allergies), "Нет"):
			none++
		default:
			allergy++
		}
		if strings.TrimSpace(g.Wishes) != "" {
			wishes++
		}
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Актуальных анкет: %d\nОжидаем гостей: %d\nНе придут: %d (из них изменили планы: %d)\nПока не решили: %d\n", len(guests), expected, declined+changed, changed, unsure)
	fmt.Fprintf(&out, "\nПодтверждение визита\nПодтвердили: %d\nЖдём ответа: %d\nЕщё не запрошено: %d\nБез привязки к Telegram: %d\n", confirmed, pending, expected-confirmed-pending-unlinked, unlinked)
	fmt.Fprintf(&out, "\nТолько для тех, кто придёт\nТрансфер нужен: %d · не нужен: %d\n\nНапитки · возможны несколько ответов\n", transfer["Да"], transfer["Нет"])
	for _, d := range domain.Drinks {
		fmt.Fprintf(&out, "%s: %d\n", d, drinks[d])
	}
	fmt.Fprintf(&out, "Без ответа: %d\n\nАллергии и непереносимость\nУказаны: %d · нет: %d · без ответа: %d\nПожелания: есть — %d · нет — %d\n\n/guests — ответы поимённо", empty, allergy, none, unknown, wishes, expected-wishes)
	return out.String(), nil
}
