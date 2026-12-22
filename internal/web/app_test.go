package web_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wedding/internal/domain"
	"wedding/internal/storage"
	"wedding/internal/usecase"
	"wedding/internal/web"
)

type replies []domain.Reply

func TestWebsiteDecline(t *testing.T) {
	db, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.SetAdmin(1); err != nil {
		t.Fatal(err)
	}
	reg := usecase.Registration{Replies: db, Start: time.Now().Add(time.Hour)}
	app := web.New(reg, "")
	post := func(body string, status int) string {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/rsvp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != status {
			t.Fatal(res.StatusCode, status)
		}
		if status != 201 {
			return ""
		}
		var result struct{ DeclineToken, TelegramStart string }
		if err = json.NewDecoder(res.Body).Decode(&result); err != nil || result.DeclineToken == "" || result.TelegramStart != "" {
			t.Fatal("missing web-only link", err)
		}
		return result.DeclineToken
	}
	data := `{"name":"Ирина","attendance":"Да, приду","transfer":"Нет","drinks":["Вино"],"allergies":"Орехи","wishes":""}`
	token := post(data, 201)
	body := `{"declineToken":"` + token + `"}`
	post(`{"declineToken":"invalid"}`, 410)
	if ok, err := reg.Decline(token, reg.Start); err != nil || ok {
		t.Fatal("late cancellation", err)
	}
	claim, err := db.ReplyLink(1, time.Now())
	if err != nil || claim == "" {
		t.Fatal(err)
	}
	post(body, 200)
	post(body, 410)
	if r, err := db.ReplyByID(1); err != nil || r.Name != "Ирина" || !r.Valid() || r.Confirmation != "no" || r.Attendance != domain.Declined {
		t.Fatal(r, err)
	}
	if ok, err := db.Claim(7, claim, time.Now(), usecase.Chat{}); err != nil || ok {
		t.Fatal("link still active", err)
	}
	if alerts, err := db.PendingAlerts(); err != nil || len(alerts) != 1 {
		t.Fatal(err, alerts)
	}
	r, err := db.ReplyByID(1)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _, err := db.DeleteReply(1, 1, r); err != nil || !ok {
		t.Fatal(err)
	}
	if alerts, err := db.PendingAlerts(); err != nil || len(alerts) != 0 {
		t.Fatal(err, alerts)
	}
	token = post(data, 201)
	claim, err = db.ReplyLink(2, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := db.Claim(7, claim, time.Now(), usecase.Chat{}); err != nil || !ok {
		t.Fatal(err)
	}
	post(`{"declineToken":"`+token+`"}`, 410)
}

func (r *replies) Save(v domain.Reply) (usecase.ReplyLinks, error) {
	*r = append(*r, v)
	return usecase.ReplyLinks{Telegram: "example"}, nil
}
func (r *replies) UpdateWeb(string, domain.Reply) (usecase.ReplyLinks, error) {
	return usecase.ReplyLinks{}, usecase.ErrExpired
}
func (r *replies) DeclineWeb(string) (bool, error) { return false, nil }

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

func TestEditPersonalLink(t *testing.T) {
	db, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reg := usecase.Registration{Replies: db, Start: time.Now().Add(time.Hour)}
	if err = db.SetAdmin(1); err != nil {
		t.Fatal(err)
	}
	app := web.New(reg, "TestBot")
	type result struct{ EditToken, TelegramStart string }
	post := func(body string, status int) result {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/rsvp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != status {
			t.Fatalf("got %d want %d", res.StatusCode, status)
		}
		var out result
		if status < 300 {
			if err := json.NewDecoder(res.Body).Decode(&out); err != nil || out.EditToken == "" || !strings.HasPrefix(out.TelegramStart, "claim_") {
				t.Fatal("missing links", err)
			}
		}
		return out
	}
	first := post(`{"name":"Ирина","attendance":"К сожалению, не смогу","drinks":[],"wishes":""}`, 201)
	prefix := `{"editToken":"` + first.EditToken + `",`
	unsure := `"attendance":"Пока не знаю","drinks":[],"wishes":""}`
	post(prefix+`"name":"Чужое имя",`+unsure, 400)
	post(prefix+`"attendance":"Да, приду","drinks":[],"wishes":""}`, 400)
	post(`{"editToken":"invalid",`+unsure, 410)
	post(prefix+unsure, 200)
	pending, err := db.PendingAlerts()
	if err != nil || len(pending) != 1 || pending[0].Attendance != domain.Unsure {
		t.Fatal(pending, err)
	}
	last := post(prefix+`"attendance":"Да, приду","transfer":"Да","drinks":["Вино"],"wishes":""}`, 200)
	if err = db.AlertSent(pending[0]); err != nil {
		t.Fatal(err)
	}
	pending, err = db.PendingAlerts()
	if err != nil || len(pending) != 1 || pending[0].Attendance != domain.Attending {
		t.Fatal(pending, err)
	}
	if last.EditToken != first.EditToken {
		t.Fatal("lost edit access")
	}
	rows, err := db.CurrentGuests()
	if err != nil || len(rows) != 1 || rows[0].Name != "Ирина" || rows[0].ID != 1 || rows[0].Attendance != domain.Attending {
		t.Fatal(rows, err)
	}
	if _, err := reg.Update(first.EditToken, domain.Reply{}, reg.Start); err != usecase.ErrExpired {
		t.Fatal(err)
	}
	for _, link := range []result{first, last} {
		ok, err := db.Claim(7, strings.TrimPrefix(link.TelegramStart, "claim_"), time.Now(), usecase.Chat{})
		if err != nil || ok != (link == last) {
			t.Fatal(ok, err)
		}
	}
	post(prefix+unsure, 410)
}
