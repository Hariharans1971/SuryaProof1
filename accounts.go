package main

import (
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,39}$`)

func (a *App) finishAccount(w http.ResponseWriter, r *http.Request, tx pgx.Tx, username string, status int) {
	ctx := r.Context()
	if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE id=$1 OR expires<=now()", digest([]byte(token(r, "surya_sid")))); err != nil {
		storageError(w, err)
		return
	}
	sid, check := key(), key()
	if _, err := tx.Exec(ctx, "INSERT INTO sessions VALUES ($1,$2,now()+interval '8 hours')", digest([]byte(sid)), username); err != nil {
		storageError(w, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		storageError(w, err)
		return
	}
	a.cookie(w, "surya_sid", sid, 28800)
	a.cookie(w, "surya_csrf", check, 28800)
	reply(w, status, map[string]string{"csrf": check})
}

func (a *App) signup(w http.ResponseWriter, r *http.Request) {
	if !csrf(r) {
		fail(w, 403, "Refresh the page and try again.")
		return
	}
	var input struct {
		Username  string
		Password  string
		Workspace string
		Invite    string
	}
	if !decode(w, r, &input) {
		return
	}
	username := strings.TrimSpace(input.Username)
	workspaceName := strings.TrimSpace(input.Workspace)
	invite := strings.TrimSpace(input.Invite)
	if !usernamePattern.MatchString(username) || len(input.Password) < 12 || len(input.Password) > 72 {
		fail(w, 400, "Use a lowercase username of 3–40 characters and a password of 12–72 bytes.")
		return
	}
	if username == "coordinator" || username == "reviewer" || username == "technician" {
		fail(w, 409, "Choose a different username. This one is reserved for the demo.")
		return
	}
	if invite == "" && !bounded(workspaceName, 100) || invite != "" && len(invite) != 64 {
		fail(w, 400, "Enter a workspace name or a valid team invite code.")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost)
	if err != nil {
		storageError(w, err)
		return
	}
	ctx := r.Context()
	tx, err := a.db.Begin(ctx)
	if err != nil {
		storageError(w, err)
		return
	}
	defer tx.Rollback(ctx)
	workspace, role := "workspace-"+key(), "coordinator"
	if invite != "" {
		err = tx.QueryRow(ctx, `DELETE FROM workspace_invites WHERE id=$1 AND expires>now()
   RETURNING workspace,workspace_name,role`, digest([]byte(invite))).Scan(&workspace, &workspaceName, &role)
		if errors.Is(err, pgx.ErrNoRows) {
			fail(w, 400, "Invite expired or already used. Ask for a new code.")
			return
		}
		if err != nil {
			storageError(w, err)
			return
		}
	}
	tag, err := tx.Exec(ctx, `INSERT INTO users(username,password,workspace,role,workspace_name)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT(username) DO NOTHING`, username, hash, workspace, role, workspaceName)
	if err != nil {
		storageError(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		fail(w, 409, "Choose a different username.")
		return
	}
	a.finishAccount(w, r, tx, username, 201)
}

func (a *App) invite(w http.ResponseWriter, r *http.Request, actor Actor) {
	if actor.Role != "coordinator" {
		fail(w, 403, "Only a coordinator can invite teammates.")
		return
	}
	var input struct{ Role string }
	if !decode(w, r, &input) {
		return
	}
	if input.Role != "technician" && input.Role != "reviewer" {
		fail(w, 400, "Choose technician or reviewer.")
		return
	}
	code := key()
	if _, err := a.db.Exec(r.Context(), `INSERT INTO workspace_invites VALUES ($1,$2,$3,$4, now()+interval '24 hours')`,
		digest([]byte(code)), actor.Workspace, actor.WorkspaceName, input.Role); err != nil {
		storageError(w, err)
		return
	}
	reply(w, 201, map[string]string{"code": code})
}
