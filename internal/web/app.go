package web

import (
	"encoding/json"
	"errors"
	"mime"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/static"
	"wedding/internal/domain"
	"wedding/internal/usecase"
)

func New(reg usecase.Registration, username string) *fiber.App {
	return NewWithBot(reg, func() string { return username })
}

func NewWithBot(reg usecase.Registration, username func() string) *fiber.App {
	app := fiber.New(fiber.Config{BodyLimit: 16384, ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second})
	app.Use(func(c fiber.Ctx) error {
		c.Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; frame-ancestors 'none'; object-src 'none'; form-action 'self'; img-src 'self' data:")
		c.Set("Referrer-Policy", "no-referrer")
		c.Set("X-Content-Type-Options", "nosniff")
		c.Set("X-Frame-Options", "DENY")
		c.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		c.Set("X-Robots-Tag", "noindex, nofollow, noarchive")
		return c.Next()
	})
	app.Get("/api/telegram", func(c fiber.Ctx) error {
		return c.JSON(fiber.Map{"username": username()})
	})
	app.Post("/api/rsvp", func(c fiber.Ctx) error {
		if c.Get("Sec-Fetch-Site") == "cross-site" {
			return fiber.ErrForbidden
		}
		media, _, err := mime.ParseMediaType(c.Get("Content-Type"))
		if err != nil || media != "application/json" {
			return fiber.ErrUnsupportedMediaType
		}
		var input struct {
			domain.Reply
			Wishes       *string `json:"wishes"`
			EditToken    *string `json:"editToken"`
			DeclineToken *string `json:"declineToken"`
		}
		c.Set("Cache-Control", "no-store")
		if json.Unmarshal(c.Body(), &input) != nil {
			return fiber.ErrBadRequest
		}
		if input.DeclineToken != nil {
			if input.EditToken != nil || input.Wishes != nil || input.Name != "" || input.Attendance != "" {
				return fiber.ErrBadRequest
			}
			changed, err := reg.Decline(*input.DeclineToken, time.Now())
			if err != nil {
				return fiber.ErrInternalServerError
			}
			if !changed {
				return fiber.ErrGone
			}
			return c.JSON(fiber.Map{"declined": true})
		}
		if input.Wishes == nil {
			return fiber.ErrBadRequest
		}
		input.Reply.Wishes = *input.Wishes
		var links usecase.ReplyLinks
		status := fiber.StatusCreated
		if input.EditToken != nil {
			status = fiber.StatusOK
			links, err = reg.Update(*input.EditToken, input.Reply, time.Now())
		} else {
			links, err = reg.Submit(input.Reply)
		}
		if errors.Is(err, usecase.ErrExpired) {
			return fiber.ErrGone
		}
		if err != nil {
			if errors.Is(err, usecase.ErrInvalid) {
				return fiber.ErrBadRequest
			}
			return fiber.ErrInternalServerError
		}
		result := fiber.Map{"saved": true}
		if username() != "" && links.Telegram != "" {
			result["telegramStart"] = "claim_" + links.Telegram
		}
		if links.Decline != "" && time.Now().Before(reg.Start) {
			result["declineToken"] = links.Decline
		}
		if links.Edit != "" && time.Now().Before(reg.Start) {
			result["editToken"] = links.Edit
		}
		return c.Status(status).JSON(result)
	})
	app.Use(static.New("dist"))
	return app
}
