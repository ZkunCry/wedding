package usecase

import (
	"errors"
	"strings"
	"time"

	"wedding/internal/domain"
)

var ErrInvalid = errors.New("invalid RSVP")

type ReplyLinks struct {
	Telegram, Decline string
}

type Replies interface {
	Save(domain.Reply) (ReplyLinks, error)
	DeclineWeb(string) (bool, error)
}

type Registration struct {
	Replies Replies
	Start   time.Time
}

func (r Registration) Submit(reply domain.Reply) (ReplyLinks, error) {
	if !reply.Valid() {
		return ReplyLinks{}, ErrInvalid
	}
	reply.Name = strings.TrimSpace(reply.Name)
	return r.Replies.Save(reply)
}

func (r Registration) Decline(token string, now time.Time) (bool, error) {
	if token == "" || len(token) > 64 || !now.Before(r.Start) {
		return false, nil
	}
	return r.Replies.DeclineWeb(token)
}
