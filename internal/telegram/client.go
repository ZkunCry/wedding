package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"wedding/internal/usecase"
)

type Client struct {
	base string
	http *http.Client
}

func New(token string) *Client {
	return &Client{base: "https://api.telegram.org/bot" + token + "/", http: &http.Client{
		Timeout:       35 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

var errUnchanged = errors.New("telegram: message unchanged")
var errBlocked = errors.New("telegram: chat unavailable")

func (c *Client) call(ctx context.Context, method string, body any, result any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+method, bytes.NewReader(data))
	if err != nil {
		return errors.New("invalid Telegram URL")
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	// Transport errors may contain the bot token in the URL.
	if err != nil {
		return fmt.Errorf("Telegram %s: connection failed", method)
	}
	defer res.Body.Close()
	var envelope struct {
		Description string          `json:"description"`
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	err = json.NewDecoder(res.Body).Decode(&envelope)
	if method == "editMessageText" && res.StatusCode == 400 && strings.Contains(envelope.Description, "message is not modified") {
		return errUnchanged
	}
	if res.StatusCode == 403 && method == "sendMessage" {
		return errBlocked
	}
	if err != nil || !envelope.OK || res.StatusCode != 200 {
		if seconds := envelope.Parameters.RetryAfter; seconds > 0 {
			wait(ctx, time.Duration(seconds)*time.Second)
		}
		return fmt.Errorf("Telegram %s: HTTP %d", method, res.StatusCode)
	}
	if result != nil {
		return json.Unmarshal(envelope.Result, result)
	}
	return nil
}

func (c *Client) Username(ctx context.Context) (string, error) {
	var me struct {
		Username string `json:"username"`
	}
	if err := c.call(ctx, "getMe", struct{}{}, &me); err != nil {
		return "", err
	}
	if me.Username == "" {
		return "", errors.New("missing Telegram username")
	}
	return me.Username, nil
}

func messageBody(id int64, m usecase.Message) map[string]any {
	markup := map[string]any{"remove_keyboard": true}
	if m.VisitID > 0 {
		prefix := fmt.Sprintf("visit:%d:", m.VisitID)
		markup = map[string]any{"inline_keyboard": [][]map[string]string{
			{{"text": "Да, приду", "callback_data": prefix + "yes"}},
			{{"text": "Нет, планы поменялись", "callback_data": prefix + "no"}},
		}}
	} else if len(m.Buttons) > 0 {
		var rows [][]map[string]any
		for _, buttons := range m.Buttons {
			var row []map[string]any
			for _, button := range buttons {
				key := map[string]any{"text": button.Label}
				if strings.HasPrefix(button.Action, "https://t.me/") {
					key["copy_text"] = map[string]string{"text": button.Action}
				} else {
					key["callback_data"] = button.Action
				}
				row = append(row, key)
			}
			rows = append(rows, row)
		}
		markup = map[string]any{"inline_keyboard": rows}
	}
	return map[string]any{
		"chat_id": id, "text": m.Text, "reply_markup": markup,
		"link_preview_options": map[string]bool{"is_disabled": true},
	}
}

func (c *Client) Send(ctx context.Context, id int64, m usecase.Message) error {
	return c.call(ctx, "sendMessage", messageBody(id, m), nil)
}

type incoming struct {
	ID   int64  `json:"message_id"`
	Text string `json:"text"`
	From struct {
		ID int64 `json:"id"`
	} `json:"from"`
	Chat struct {
		ID   int64  `json:"id"`
		Type string `json:"type"`
	} `json:"chat"`
}

type callback struct {
	ID   string `json:"id"`
	Data string `json:"data"`
	From struct {
		ID int64 `json:"id"`
	} `json:"from"`
	Message incoming `json:"message"`
}

type update struct {
	ID       int64     `json:"update_id"`
	Message  incoming  `json:"message"`
	Callback *callback `json:"callback_query"`
}

func (c *Client) handleButton(ctx context.Context, bot *usecase.Bot, updateID int64, q *callback) error {
	chat := q.Message.Chat
	if strings.HasPrefix(q.Data, "visit:") || chat.Type != "private" || chat.ID <= 0 || chat.ID != q.From.ID {
		return c.handleVisit(ctx, bot, q)
	}
	reply, err := bot.Click(chat.ID, updateID, q.Data, time.Now())
	if err != nil {
		return err
	}
	ack := map[string]any{"callback_query_id": q.ID}
	if q.Data == "/stats" {
		ack["text"] = "Статистика обновлена"
	}
	if err := c.call(ctx, "answerCallbackQuery", ack, nil); err != nil {
		log.Print(err)
	}
	// Keep issued links and refusal alerts available in the chat.
	if q.Message.ID > 0 && len(reply.Buttons) > 0 && !strings.Contains(q.Message.Text, "https://t.me/") && !strings.HasPrefix(q.Message.Text, "Отказ от участия") {
		body := messageBody(chat.ID, reply)
		body["message_id"] = q.Message.ID
		err = c.call(ctx, "editMessageText", body, nil)
		if err == nil || errors.Is(err, errUnchanged) {
			return nil
		}
	}
	if err = c.Send(ctx, chat.ID, reply); errors.Is(err, errBlocked) {
		return nil
	}
	return err
}

func (c *Client) handleVisit(ctx context.Context, bot *usecase.Bot, q *callback) error {
	chat := q.Message.Chat
	answer := "Кнопка недоступна."
	changed := false
	parts := strings.Split(q.Data, ":")
	if chat.Type == "private" && chat.ID > 0 && chat.ID == q.From.ID && len(parts) == 3 && parts[0] == "visit" {
		if id, err := strconv.ParseInt(parts[1], 10, 64); err == nil && id > 0 {
			answer, changed, err = bot.Confirm(chat.ID, id, parts[2], time.Now())
			if err != nil {
				return err
			}
		}
	}
	if err := c.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": q.ID, "text": answer, "show_alert": true}, nil); err != nil {
		log.Print(err)
	}
	if err := bot.SendAlerts(ctx, c); err != nil {
		log.Print(err)
	}
	if changed && q.Message.ID > 0 {
		if err := c.call(ctx, "editMessageReplyMarkup", map[string]any{"chat_id": chat.ID, "message_id": q.Message.ID, "reply_markup": map[string]any{"inline_keyboard": [][]string{}}}, nil); err != nil {
			log.Print(err)
		}
	}
	return nil
}

func (c *Client) poll(ctx context.Context, bot *usecase.Bot, offset *int64) error {
	var updates []update
	// Each chat persists one replayable answer. Confirm it before processing the next input.
	err := c.call(ctx, "getUpdates", map[string]any{
		"offset": *offset, "limit": 1, "timeout": 20, "allowed_updates": []string{"message", "callback_query"},
	}, &updates)
	if err != nil {
		return err
	}
	for _, u := range updates {
		m := u.Message
		if u.Callback != nil {
			if err := c.handleButton(ctx, bot, u.ID, u.Callback); err != nil {
				return err
			}
		} else if m.Chat.Type == "private" && m.Chat.ID > 0 && m.From.ID == m.Chat.ID && m.Text != "" {
			reply, err := bot.Handle(m.Chat.ID, u.ID, m.Text, time.Now())
			if err != nil {
				return err
			}
			if err := c.Send(ctx, m.Chat.ID, reply); err != nil && !errors.Is(err, errBlocked) {
				return err
			}
		}
		*offset = u.ID + 1
	}
	return nil
}

func wait(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func (c *Client) Run(ctx context.Context, bot *usecase.Bot) {
	if err := c.menuCommands(ctx); err != nil {
		log.Print(err)
	} else {
		log.Print("Telegram menu ready")
	}
	var offset int64
	var nextCheck time.Time
	for ctx.Err() == nil {
		now := time.Now()
		if !now.Before(nextCheck) {
			if err := bot.Remind(ctx, now, c); err != nil {
				log.Print(err)
			}
			nextCheck = now.Add(time.Minute)
		}
		if err := c.poll(ctx, bot, &offset); err != nil && ctx.Err() == nil {
			log.Print(err)
			wait(ctx, 5*time.Second)
		}
	}
}
