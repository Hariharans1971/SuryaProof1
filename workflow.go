package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
)

var actionRoles = map[string]string{
	"notice": "coordinator", "add_item": "coordinator", "withdraw": "coordinator",
	"review": "coordinator", "export": "coordinator", "submit": "coordinator",
	"item": "reviewer", "approve": "reviewer", "return": "reviewer",
}

func (a *App) action(w http.ResponseWriter, r *http.Request, actor Actor) {
	cmd, ok := parse(w, r)
	if !ok {
		return
	}
	if cmd.Action != "visit" && actionRoles[cmd.Action] != actor.Role ||
		cmd.Action == "visit" && actor.Role != "coordinator" && actor.Role != "technician" {
		fail(w, 403, "Your role cannot perform this action.")
		return
	}
	ctx := r.Context()
	tx, err := a.db.Begin(ctx)
	if err != nil {
		storageError(w, err)
		return
	}
	defer tx.Rollback(ctx)
	c, err := readCase(ctx, tx, actor.Workspace, id(r, "id"), true)
	if err != nil {
		storageError(w, err)
		return
	}
	if cmd.Action == "export" && (c.Status == "queued" || c.Status == "exported" || c.Status == "submitted") &&
		(cmd.Revision == c.ExportRevision || cmd.Revision == c.Revision) {
		reply(w, 200, c)
		return
	}
	if c.Revision != cmd.Revision {
		fail(w, 409, "Case changed. Reload it and try again.")
		return
	}
	valid := false
	message := ""
	switch cmd.Action {
	case "notice":
		due, e := dueDate(cmd.Due)
		valid = e == nil && bounded(cmd.Notice, 2500)
		if valid {
			message = fmt.Sprintf("Notice revised. Previous deadline: %s. Previous notice: %s", c.Due, c.Notice)
			c.Notice, c.Due, c.Status, c.Receipt, c.Packet = cmd.Notice, due, "open", "", ""
		}
	case "add_item":
		valid = c.Status == "open" && bounded(cmd.Label, 140) && len(c.Items) < 30
		if valid {
			c.Items = append(c.Items, Item{ID: int64(len(c.Items) + 1), Label: cmd.Label, Status: "missing"})
			message = "Evidence requested: " + cmd.Label
		}
	case "withdraw":
		item := c.item(cmd.ItemID)
		valid = c.Status == "open" && item != nil && item.Status != "withdrawn" && bounded(cmd.Reason, 240)
		if valid {
			item.Status, item.Reason = "withdrawn", cmd.Reason
			message = "Requirement withdrawn: " + item.Label + " — " + item.Reason
		}
	case "visit":
		valid = c.Status == "open" && len(c.Visits) < 50 && bounded(cmd.Notes, 1500)
		if valid {
			c.Visits = append(c.Visits, Visit{cmd.Notes, stamp()})
			message = "Service visit recorded"
		}
	case "review":
		valid = c.Status == "open" && c.ready(false)
		if valid {
			c.Status = "in_review"
			message = "Review requested"
		}
	case "return":
		valid = c.Status == "in_review"
		if valid {
			c.Status = "open"
			message = "Case returned for correction"
		}
	case "item":
		item := c.item(cmd.ItemID)
		valid = c.Status == "in_review" && item != nil && item.Status == "submitted" &&
			(cmd.Status == "accepted" || cmd.Status == "rejected" && bounded(cmd.Reason, 240))
		if valid {
			item.Status = cmd.Status
			item.Reason = ""
			if cmd.Status == "rejected" {
				item.Reason = cmd.Reason
				c.Status = "open"
			}
			message = fmt.Sprintf("%s: %s %s", item.Label, item.Status, item.Reason)
		}
	case "approve":
		valid = c.Status == "in_review" && c.ready(true)
		if valid {
			c.Status = "approved"
			message = "Case approved"
		}
	case "export":
		valid = c.Status == "approved"
		if valid {
			raw, e := json.Marshal(c)
			if e != nil {
				storageError(w, e)
				return
			}
			_, err = tx.Exec(ctx, "INSERT INTO exports(case_id,revision,snapshot) VALUES ($1,$2,$3)", c.ID, c.Revision, raw)
			c.Status, c.ExportRevision = "queued", c.Revision
			message = "Versioned packet queued"
		}
	case "submit":
		valid = c.Status == "exported" && bounded(cmd.Receipt, 140)
		if valid {
			_, err = tx.Exec(ctx, "UPDATE exports SET receipt=$1 WHERE case_id=$2 AND revision=$3 AND done", cmd.Receipt, c.ID, c.ExportRevision)
			c.Status, c.Receipt = "submitted", cmd.Receipt
			message = "External submission recorded: " + cmd.Receipt
		}
	}
	if !valid {
		fail(w, 409, "Action unavailable. Check the case status and required fields.")
		return
	}
	if err == nil {
		c.change(message + " • " + actor.Username)
		err = saveCase(ctx, tx, c)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		storageError(w, err)
		return
	}
	reply(w, 200, c)
}

func (a *App) upload(w http.ResponseWriter, r *http.Request, actor Actor) {
	if actor.Role != "technician" {
		fail(w, 403, "Only technicians can attach proof.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 6<<20)
	if err := r.ParseMultipartForm(6 << 20); err != nil {
		fail(w, 400, "Upload a JPEG or PNG of up to 5 MB.")
		return
	}
	defer r.MultipartForm.RemoveAll()
	file, header, err := r.FormFile("file")
	if err != nil || header.Size > 5<<20 {
		fail(w, 400, "Upload a JPEG or PNG of up to 5 MB.")
		return
	}
	defer file.Close()
	raw, err := io.ReadAll(file)
	if err != nil {
		fail(w, 400, "Could not read the photo.")
		return
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "jpeg" && format != "png") || int64(config.Width)*int64(config.Height) > 12_000_000 {
		fail(w, 400, "Use a JPEG or PNG under 12 megapixels.")
		return
	}
	photo, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		fail(w, 400, "Could not decode the photo.")
		return
	}
	var out bytes.Buffer
	if err = jpeg.Encode(&out, photo, &jpeg.Options{Quality: 84}); err != nil || out.Len() > 5<<20 {
		fail(w, 400, "The encoded photo is too large.")
		return
	}
	revision, _ := strconv.ParseInt(r.FormValue("revision"), 10, 64)
	itemID, _ := strconv.ParseInt(r.FormValue("item_id"), 10, 64)
	ctx := r.Context()
	tx, err := a.db.Begin(ctx)
	if err != nil {
		storageError(w, err)
		return
	}
	defer tx.Rollback(ctx)
	c, err := readCase(ctx, tx, actor.Workspace, id(r, "id"), true)
	if err != nil {
		storageError(w, err)
		return
	}
	item := c.item(itemID)
	if c.Status != "open" || c.Revision != revision || item == nil ||
		(item.Status != "missing" && item.Status != "submitted" && item.Status != "rejected") {
		fail(w, 409, "Case or checklist changed. Reload before uploading.")
		return
	}
	evidenceID := key()
	_, err = tx.Exec(ctx, "INSERT INTO evidence VALUES ($1,$2,$3)", evidenceID, c.ID, out.Bytes())
	if err == nil {
		name := filepath.Base(strings.ReplaceAll(header.Filename, "\\", "/"))
		if len(name) > 160 {
			name = "Evidence photo"
		}
		item.Evidence = &Evidence{URL: fmt.Sprintf("/api/cases/%d/evidence/%s", c.ID, evidenceID),
			Name: name, ID: evidenceID, Digest: digest(out.Bytes())}
		item.Status, item.Reason = "submitted", ""
		c.change("Evidence attached: " + item.Label + " • " + actor.Username)
		err = saveCase(ctx, tx, c)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		storageError(w, err)
		return
	}
	reply(w, 200, c)
}
func (a *App) evidence(w http.ResponseWriter, r *http.Request, actor Actor) {
	var data []byte
	err := a.db.QueryRow(r.Context(), `SELECT e.content FROM evidence e JOIN cases c ON c.id=e.case_id
 WHERE c.workspace=$1 AND c.id=$2 AND e.id=$3`, actor.Workspace, id(r, "id"), r.PathValue("key")).Scan(&data)
	if err != nil {
		storageError(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Disposition", `attachment; filename="evidence.jpg"`)
	_, _ = w.Write(data)
}
func (a *App) packet(w http.ResponseWriter, r *http.Request, actor Actor) {
	if actor.Role == "technician" {
		fail(w, 403, "Review or coordination role required.")
		return
	}
	var data []byte
	err := a.db.QueryRow(r.Context(), `SELECT e.content FROM exports e JOIN cases c ON c.id=e.case_id
 WHERE c.workspace=$1 AND c.id=$2 AND e.revision=$3 AND e.done`, actor.Workspace, id(r, "id"), id(r, "revision")).Scan(&data)
	if err != nil {
		storageError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="SP-%04d-v%d.pdf"`, id(r, "id"), id(r, "revision")))
	_, _ = w.Write(data)
}
