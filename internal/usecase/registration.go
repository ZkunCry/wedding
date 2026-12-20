package usecase

import (
	"errors"
	"strings"
	"wedding/internal/domain"
)

var ErrInvalid = errors.New("invalid RSVP")

type Replies interface {
	Save(domain.Reply) (string, error)
}

type Registration struct{ Replies Replies }

func (r Registration) Submit(reply domain.Reply) (string, error) {
	if !reply.Valid() {
		return "", ErrInvalid
	}
	reply.Name = strings.TrimSpace(reply.Name)
	return r.Replies.Save(reply)
}
