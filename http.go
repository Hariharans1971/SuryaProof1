package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

func reply(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}
func fail(w http.ResponseWriter, status int, message string) {
	reply(w, status, map[string]string{"error": message})
}
func storageError(w http.ResponseWriter, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, 404, "Record not found.")
		return
	}
	log.Printf("request failed: %T", err)
	fail(w, 500, "Could not complete this request.")
}
func parse(w http.ResponseWriter, r *http.Request) (Command, bool) {
	var command Command
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	decoder := json.NewDecoder(r.Body)
	err := decoder.Decode(&command)
	if err != nil {
		fail(w, 400, "Send a valid JSON request.")
		return command, false
	}
	return command, true
}
func key() string {
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(random[:])
}
func digest(input []byte) string {
	hash := sha256.Sum256(input)
	return hex.EncodeToString(hash[:])
}
func id(r *http.Request, name string) int64 {
	n, _ := strconv.ParseInt(r.PathValue(name), 10, 64)
	return n
}
func bounded(value string, max int) bool { return strings.TrimSpace(value) != "" && len(value) <= max }
func dueDate(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t.Format(time.RFC3339), nil
	}
	t, err := time.ParseInLocation("2006-01-02T15:04", value, time.FixedZone("IST", 19800))
	if err != nil {
		return "", err
	}
	return t.Format(time.RFC3339), nil
}
func (a *App) cookie(w http.ResponseWriter, name, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteStrictMode, MaxAge: age})
}
func token(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}
func csrf(r *http.Request) bool {
	expected := token(r, "surya_csrf")
	return len(expected) == 64 && subtle.ConstantTimeCompare([]byte(expected), []byte(r.Header.Get("X-CSRFToken"))) == 1
}
func (a *App) actor(r *http.Request) (Actor, error) {
	var actor Actor
	err := a.db.QueryRow(r.Context(), `
 SELECT u.username,u.role,u.workspace FROM sessions s JOIN users u ON u.username=s.username
 WHERE s.id=$1 AND s.expires>now()`, digest([]byte(token(r, "surya_sid")))).Scan(&actor.Username, &actor.Role, &actor.Workspace)
	return actor, err
}
func (a *App) session(w http.ResponseWriter, r *http.Request) {
	value := token(r, "surya_csrf")
	if len(value) != 64 {
		value = key()
		a.cookie(w, "surya_csrf", value, 0)
	}
	result := map[string]any{"csrf": value, "user": nil, "ai": false}
	actor, err := a.actor(r)
	if err == nil {
		result["user"] = actor
		result["ai"] = actor.Workspace == "Synthetic installer" && aiModel() != ""
	} else if !errors.Is(err, pgx.ErrNoRows) {
		storageError(w, err)
		return
	}
	reply(w, 200, result)
}
func (a *App) login(w http.ResponseWriter, r *http.Request) {
	if !csrf(r) {
		fail(w, 403, "Refresh the session.")
		return
	}
	cmd, ok := parse(w, r)
	if !ok {
		return
	}
	if !bounded(cmd.Username, 120) || !bounded(cmd.Password, 72) {
		fail(w, 400, "Enter valid credentials.")
		return
	}
	ctx := r.Context()
	var hash []byte
	err := a.db.QueryRow(ctx, "SELECT password FROM users WHERE username=$1", cmd.Username).Scan(&hash)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		storageError(w, err)
		return
	}
	if err != nil || bcrypt.CompareHashAndPassword(hash, []byte(cmd.Password)) != nil {
		fail(w, 401, "Check your credentials.")
		return
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		storageError(w, err)
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "DELETE FROM sessions WHERE id=$1 OR expires<=now()", digest([]byte(token(r, "surya_sid")))); err != nil {
		storageError(w, err)
		return
	}
	sid, check := key(), key()
	if _, err = tx.Exec(ctx, "INSERT INTO sessions VALUES ($1,$2,now()+interval '8 hours')", digest([]byte(sid)), cmd.Username); err != nil {
		storageError(w, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		storageError(w, err)
		return
	}
	a.cookie(w, "surya_sid", sid, 28800)
	a.cookie(w, "surya_csrf", check, 28800)
	reply(w, 200, map[string]string{"csrf": check})
}
func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	if !csrf(r) {
		fail(w, 403, "Refresh the session.")
		return
	}
	if _, err := a.db.Exec(r.Context(), "DELETE FROM sessions WHERE id=$1", digest([]byte(token(r, "surya_sid")))); err != nil {
		storageError(w, err)
		return
	}
	a.cookie(w, "surya_sid", "", -1)
	check := key()
	a.cookie(w, "surya_csrf", check, 0)
	reply(w, 200, map[string]string{"csrf": check})
}
func (a *App) auth(next func(http.ResponseWriter, *http.Request, Actor)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" && !csrf(r) {
			fail(w, 403, "Refresh the session.")
			return
		}
		actor, err := a.actor(r)
		if errors.Is(err, pgx.ErrNoRows) {
			fail(w, 401, "Sign in to continue.")
			return
		}
		if err != nil {
			storageError(w, err)
			return
		}
		next(w, r, actor)
	}
}
func (a *App) list(w http.ResponseWriter, r *http.Request, actor Actor) {
	rows, err := a.db.Query(r.Context(), "SELECT data FROM cases WHERE workspace=$1 ORDER BY id DESC LIMIT 200", actor.Workspace)
	if err != nil {
		storageError(w, err)
		return
	}
	defer rows.Close()
	results := []Case{}
	for rows.Next() {
		var raw []byte
		var c Case
		if err = rows.Scan(&raw); err == nil {
			err = json.Unmarshal(raw, &c)
		}
		if err != nil {
			storageError(w, err)
			return
		}
		c.Items = nil
		c.Events = nil
		c.Visits = nil
		c.Notice = ""
		results = append(results, c)
	}
	if err = rows.Err(); err != nil {
		storageError(w, err)
		return
	}
	reply(w, 200, map[string]any{"cases": results})
}
func (a *App) create(w http.ResponseWriter, r *http.Request, actor Actor) {
	if actor.Role != "coordinator" {
		fail(w, 403, "Only coordinators can open cases.")
		return
	}
	cmd, ok := parse(w, r)
	if !ok {
		return
	}
	due, err := dueDate(cmd.Due)
	if err != nil || !bounded(cmd.Title, 160) || !bounded(cmd.Installation, 160) || len(cmd.Notice) > 2500 {
		fail(w, 400, "Check title, installation, notice and due date.")
		return
	}
	ctx := r.Context()
	tx, err := a.db.Begin(ctx)
	if err != nil {
		storageError(w, err)
		return
	}
	defer tx.Rollback(ctx)
	c, err := newCase(ctx, tx, actor.Workspace, Case{Title: cmd.Title, Installation: cmd.Installation, Owner: actor.Username, Notice: cmd.Notice, Due: due})
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		storageError(w, err)
		return
	}
	reply(w, 201, c)
}
func packetURL(caseID, revision int64) string {
	return fmt.Sprintf("/api/cases/%d/packet/%d", caseID, revision)
}
func (a *App) addPackets(ctx context.Context, c *Case) error {
	rows, err := a.db.Query(ctx, "SELECT revision,receipt FROM exports WHERE case_id=$1 AND done ORDER BY revision DESC", c.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var p Packet
		if err = rows.Scan(&p.Revision, &p.Receipt); err != nil {
			return err
		}
		p.URL = packetURL(c.ID, p.Revision)
		c.Packets = append(c.Packets, p)
		if c.Status == "exported" || c.Status == "submitted" {
			if p.Revision == c.ExportRevision {
				c.Packet = p.URL
			}
		}
	}
	return rows.Err()
}
func (a *App) detail(w http.ResponseWriter, r *http.Request, actor Actor) {
	c, err := readCase(r.Context(), a.db, actor.Workspace, id(r, "id"), false)
	if err == nil && actor.Role != "technician" {
		err = a.addPackets(r.Context(), &c)
	}
	if err != nil {
		storageError(w, err)
		return
	}
	reply(w, 200, c)
}
