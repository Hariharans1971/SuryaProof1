package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

type browser struct {
	t       *testing.T
	handler http.Handler
	cookies map[string]*http.Cookie
}

func (b *browser) request(method, path, mime string, body io.Reader, status int) []byte {
	b.t.Helper()
	request := httptest.NewRequest(method, path, body)
	for _, c := range b.cookies {
		request.AddCookie(c)
	}
	if c := b.cookies["surya_csrf"]; c != nil {
		request.Header.Set("X-CSRFToken", c.Value)
	}
	request.Header.Set("Content-Type", mime)
	w := httptest.NewRecorder()
	b.handler.ServeHTTP(w, request)
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = c
		}
	}
	if w.Code != status {
		b.t.Fatalf("%s %s: expected %d, got %d %s", method, path, status, w.Code, w.Body.String())
	}
	return w.Body.Bytes()
}
func (b *browser) post(path, data string, status int) []byte {
	return b.request("POST", path, "application/json", strings.NewReader(data), status)
}
func (b *browser) get(path string, status int) []byte { return b.request("GET", path, "", nil, status) }
func decodeCase(t *testing.T, data []byte) Case {
	t.Helper()
	var c Case
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	return c
}
func TestPostgresComplaintWorkflow(t *testing.T) {
	dsn := os.Getenv("SURYAPROOF_TEST_DATABASE")
	if dsn == "" {
		t.Skip("set SURYAPROOF_TEST_DATABASE for PostgreSQL integration")
	}
	ctx := context.Background()
	control, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	schema := "surya_test_" + key()[:16]
	if _, err = control.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer control.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sql, _ := assets.ReadFile("schema.sql")
	if _, err = db.Exec(ctx, string(sql)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SURYA_ENABLE_DEMO", "1")
	demoPassword := key()
	t.Setenv("SURYA_DEMO_PASSWORD", demoPassword)
	a := &App{db: db}
	if err = a.seed(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO users(username,password,workspace,role) SELECT 'outsider',password,'Outside','coordinator' FROM users WHERE username='coordinator'`); err != nil {
		t.Fatal(err)
	}
	signIn := func(role string) *browser {
		b := &browser{t, a.routes(), map[string]*http.Cookie{}}
		b.get("/api/session", 200)
		b.post("/api/login", fmt.Sprintf(`{"username":%q,"password":%q}`, role, demoPassword), 200)
		return b
	}
	office, tech, reviewer, other := signIn("coordinator"), signIn("technician"), signIn("reviewer"), signIn("outsider")
	office.get("/", 200)
	office.get("/static/app.js", 200)
	office.get("/features", 200)
	office.get("/how-it-works", 200)
	office.get("/how-its-built", 200)
	office.get("/sign-in", 200)
	office.get("/sign-up", 200)
	office.get("/app", 200)
	office.post("/api/invites", `{"role":"coordinator"}`, 400)
	tech.post("/api/invites", `{"role":"reviewer"}`, 403)

	newBrowser := func() *browser {
		b := &browser{t, a.routes(), map[string]*http.Cookie{}}
		b.get("/api/session", 200)
		return b
	}
	account := newBrowser()
	password := key()
	account.post("/api/signup", fmt.Sprintf(`{"username":"new-owner","password":%q,"workspace":"Test shop","role":"reviewer"}`, password), 201)
	fresh := decodeCase(t, account.post("/api/cases", `{"title":"Private complaint","installation":"New shop"}`, 201))
	freshURL := fmt.Sprintf("/api/cases/%d", fresh.ID)
	office.get(freshURL, 404)
	unauth := &browser{t, a.routes(), map[string]*http.Cookie{}}
	unauth.get(freshURL, 401)
	unauth.post("/api/signup", "{}", 403)
	var teamCode struct{ Code string }
	if err := json.Unmarshal(account.post("/api/invites", `{"role":"reviewer"}`, 201), &teamCode); err != nil {
		t.Fatal(err)
	}
	teammate := newBrowser()
	teammate.post("/api/signup", fmt.Sprintf(`{"username":"new-reviewer","password":%q,"invite":%q}`, password, teamCode.Code), 201)
	teammate.get(freshURL, 200)
	teammate.post("/api/cases", `{"title":"Blocked","installation":"New shop"}`, 403)
	newBrowser().post("/api/signup", fmt.Sprintf(`{"username":"second-reviewer","password":%q,"invite":%q}`, password, teamCode.Code), 400)
	account.post("/api/logout", "{}", 200)
	account.get(freshURL, 401)
	account.post("/api/login", fmt.Sprintf(`{"username":"new-owner","password":%q}`, password), 200)
	account.get(freshURL, 200)
	c := decodeCase(t, office.post("/api/cases", `{"title":"Test inverter","installation":"Synthetic site","notice":"First notice","due":"2026-12-10T14:30"}`, 201))
	path := fmt.Sprintf("/api/cases/%d", c.ID)
	other.get(path, 404)
	change := func(b *browser, name, fields string, status int) {
		payload := fmt.Sprintf(`{"action":%q,"revision":%d%s}`, name, c.Revision, fields)
		response := b.post(path+"/action", payload, status)
		if status == 200 {
			c = decodeCase(t, response)
		}
	}
	change(reviewer, "approve", "", 409)
	change(office, "add_item", `,"label":"Inverter photo"`, 200)
	office.post(path+"/action", `{"action":"review","revision":1}`, 409)
	upload := func() {
		var encoded bytes.Buffer
		form := multipart.NewWriter(&encoded)
		f, _ := form.CreateFormFile("file", "synthetic.png")
		photo, err := os.ReadFile("examples/demo-inverter.png")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write(photo)
		_ = form.WriteField("item_id", "1")
		_ = form.WriteField("revision", fmt.Sprint(c.Revision))
		_ = form.Close()
		c = decodeCase(t, tech.request("POST", path+"/upload", form.FormDataContentType(), &encoded, 200))
	}
	upload()
	other.get(c.Items[0].Evidence.URL, 404)
	change(office, "review", "", 200)
	change(reviewer, "item", `,"item_id":1,"status":"rejected","reason":"Wrong label"`, 200)
	if c.Status != "open" {
		t.Fatal(c.Status)
	}
	upload()
	change(office, "review", "", 200)
	change(reviewer, "item", `,"item_id":1,"status":"accepted"`, 200)
	change(reviewer, "approve", "", 200)
	office.post(path+"/draft", `{"mode":"local"}`, 200)
	approved := c.Revision
	change(office, "export", "", 200)
	office.post(path+"/action", fmt.Sprintf(`{"action":"export","revision":%d}`, approved), 200)
	if c.Status != "queued" {
		t.Fatal(c.Status)
	}
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := a.processExport(ctx); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	c = decodeCase(t, office.get(path, 200))
	if len(c.Packets) != 1 || c.Status != "exported" {
		t.Fatalf("expected one export, got %+v", c)
	}
	packet := c.Packet
	original := office.get(packet, 200)
	if !bytes.HasPrefix(original, []byte("%PDF")) {
		t.Fatal("missing PDF")
	}
	other.get(packet, 404)
	tech.get(packet, 403)
	change(office, "submit", `,"receipt":"DEMO-RECEIPT"`, 200)
	change(office, "notice", `,"notice":"Corrected notice","due":"2026-12-12T17:00"`, 200)
	if !bytes.Equal(office.get(packet, 200), original) {
		t.Fatal("packet bytes changed")
	}
	change(office, "review", "", 200)
	change(reviewer, "approve", "", 200)
	change(office, "export", "", 200)
	change(office, "notice", `,"notice":"Latest notice while export is queued"`, 200)
	if _, err = a.processExport(ctx); err != nil {
		t.Fatal(err)
	}
	c = decodeCase(t, office.get(path, 200))
	if c.Status != "open" || c.Packet != "" || len(c.Packets) != 2 || c.Packets[1].Receipt != "DEMO-RECEIPT" {
		t.Fatalf("incorrect state after delayed export: %+v", c)
	}
}
