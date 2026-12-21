package telegram

import "context"

type command struct {
	Name        string `json:"command"`
	Description string `json:"description"`
}

func (c *Client) menuCommands(ctx context.Context) error {
	body := map[string]any{"scope": map[string]string{"type": "all_private_chats"}}
	var existing []command
	if err := c.call(ctx, "getMyCommands", body, &existing); err != nil {
		return err
	}
	present := map[string]bool{}
	for _, cmd := range existing {
		present[cmd.Name] = true
	}
	commands := existing
	for _, cmd := range []command{
		{"menu", "Главное меню"},
		{"my", "Посмотреть свою анкету"},
		{"decline", "Сообщить, что не смогу прийти"},
		{"rsvp", "Заполнить анкету заново"},
		{"settings", "Управление напоминаниями"},
		{"info", "Программа свадьбы и адрес"},
		{"help", "Подсказки по работе с ботом"},
	} {
		if !present[cmd.Name] && len(commands) < 100 {
			commands = append(commands, cmd)
		}
	}
	if len(commands) == len(existing) {
		return nil
	}
	body["commands"] = commands
	return c.call(ctx, "setMyCommands", body, nil)
}
