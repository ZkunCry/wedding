package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"flag"
	"log"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"wedding/internal/storage"
	"wedding/internal/telegram"
	"wedding/internal/usecase"
	"wedding/internal/web"
)

//go:embed src/event.json
var eventJSON []byte

func main() {
	adminID := flag.Int64("admin-id", 0, "Telegram user ID of the initial administrator")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := storage.Open(".data")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	if *adminID != 0 {
		if err := db.SetAdmin(*adminID); err != nil {
			log.Fatal(err)
		}
	}
	var e struct {
		Date, Zone, VenueName, Venue, Address, Map string
		Schedule                                   [][2]string
	}
	if err = json.Unmarshal(eventJSON, &e); err != nil || len(e.Schedule) == 0 {
		log.Fatal("invalid event.json")
	}
	start, err := time.Parse(time.RFC3339, e.Date+"T"+e.Schedule[0][0]+":00"+e.Zone)
	if err != nil {
		log.Fatal(err)
	}
	reg := usecase.Registration{Replies: db, Start: start}
	var username atomic.Value
	username.Store("")
	token := strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN"))
	if path := os.Getenv("TELEGRAM_BOT_TOKEN_FILE"); path != "" {
		data, err := os.ReadFile(path)
		if err != nil || len(strings.TrimSpace(string(data))) == 0 {
			log.Fatal("cannot read bot token")
		}
		token = strings.TrimSpace(string(data))
	}
	if token != "" {
		info := "Свадьба Настасьи и Евгения · " + start.Format("02.01.2006") + "\n" + e.VenueName + ", " + e.Venue + "\n" + e.Address + "\n" + e.Map + "\n\nВремя Сургута"
		for _, item := range e.Schedule {
			info += "\n" + item[0] + " — " + item[1]
		}
		client := telegram.New(token)
		go func() {
			retry := 2 * time.Second
			for ctx.Err() == nil {
				name, err := client.Username(ctx)
				if err == nil {
					bot, err := usecase.NewBot(db, start, info, name)
					if err == nil {
						username.Store(name)
						log.Printf("Telegram @%s", name)
						client.Run(ctx, bot)
						return
					}
					log.Print("Cannot load bot state")
				} else {
					log.Print(err)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(retry):
					retry = min(retry*2, time.Minute)
				}
			}
		}()
	}
	app := web.NewWithBot(reg, func() string { return username.Load().(string) })
	go func() {
		<-ctx.Done()
		if err := app.ShutdownWithTimeout(5 * time.Second); err != nil {
			log.Print(err)
		}
	}()
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	if err := app.Listen(addr); err != nil {
		log.Fatal(err)
	}
}
