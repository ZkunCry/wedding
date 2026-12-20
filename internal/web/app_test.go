package web_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"wedding/internal/domain"
	"wedding/internal/usecase"
	"wedding/internal/web"
)

type replies []domain.Reply

func (r *replies) Save(v domain.Reply) (string, error) { *r = append(*r, v); return "example", nil }

func TestPrivacy(t *testing.T) {
	var saved replies
	app := web.New(usecase.Registration{Replies: &saved}, "TestBot")
	for _, path := range []string{"/.data/wedding.db", "/.env", "/main.go", "/api/telegram"} {
		res, err := app.Test(httptest.NewRequest("GET", path, nil))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		want := 404
		if path == "/api/telegram" {
			want = 200
		}
		if res.StatusCode != want || res.Header.Get("Referrer-Policy") != "no-referrer" || !strings.Contains(res.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Errorf("unexpected response for %s", path)
		}
	}
	req := httptest.NewRequest("POST", "/api/rsvp", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 || len(saved) != 0 {
		t.Fatal("cross-site submission accepted")
	}
}

func TestWebRSVP(t *testing.T) {
	var saved replies
	app := web.New(usecase.Registration{Replies: &saved}, "WeddingTestBot")
	valid := `{"name":" Ирина ","attendance":"Да, приду","transfer":"Нет","drinks":["Вино"],"allergies":"Орехи","wishes":""}`
	for _, tc := range []struct {
		body   string
		status int
	}{
		{valid, 201},
		{strings.Replace(valid, "Вино", "Я не пью алкоголь", 1), 201},
		{`{"name":"Олег","attendance":"Пока не знаю","transfer":null,"drinks":[],"allergies":null,"wishes":""}`, 201},
		{strings.Replace(valid, " Ирина ", " ", 1), 400},
		{strings.Replace(valid, "Да, приду", "Да", 1), 400},
		{strings.Replace(valid, "Да, приду", "К сожалению, не смогу", 1), 400},
		{strings.Replace(valid, `"Нет"`, "null", 1), 400},
		{strings.Replace(valid, "Вино", "?", 1), 400},
		{strings.Replace(valid, "Вино", `Вино","Я не пью алкоголь`, 1), 400},
		{strings.Replace(valid, "Орехи", strings.Repeat("Х", 1001), 1), 400},
		{strings.Replace(valid, `"Орехи"`, "true", 1), 400},
		{strings.Replace(valid, "Орехи", " ", 1), 400},
		{strings.Replace(valid, `"wishes":""`, `"wishes":"`+strings.Repeat("Х", 1001)+`"`, 1), 400},
		{"{", 400},
	} {
		req := httptest.NewRequest("POST", "/api/rsvp", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if tc.body == valid {
			var result struct{ TelegramStart string }
			if err := json.NewDecoder(res.Body).Decode(&result); err != nil || result.TelegramStart != "claim_example" || res.Header.Get("Cache-Control") != "no-store" {
				t.Error("missing private Telegram link or cache protection", err)
			}
		}
		res.Body.Close()
		if res.StatusCode != tc.status {
			t.Errorf("%s: got %d", tc.body, res.StatusCode)
		}
	}
	if len(saved) != 3 || saved[0].Name != "Ирина" {
		t.Fatalf("saved %+v", saved)
	}
}
