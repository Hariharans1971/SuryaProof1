package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

type Case struct {
	ID             int64    `json:"id"`
	Reference      string   `json:"reference"`
	Title          string   `json:"title"`
	Installation   string   `json:"installation"`
	Status         string   `json:"status"`
	Owner          string   `json:"owner"`
	Notice         string   `json:"notice"`
	Due            string   `json:"due"`
	Revision       int64    `json:"revision"`
	ExportRevision int64    `json:"export_revision"`
	Receipt        string   `json:"receipt"`
	Items          []Item   `json:"items"`
	Events         []Entry  `json:"events"`
	Visits         []Visit  `json:"visits"`
	Packets        []Packet `json:"packets,omitempty"`
	Packet         string   `json:"packet"`
}
type Item struct {
	ID       int64     `json:"id"`
	Label    string    `json:"label"`
	Status   string    `json:"status"`
	Reason   string    `json:"reason"`
	Evidence *Evidence `json:"evidence"`
}
type Evidence struct {
	URL    string `json:"url"`
	Name   string `json:"name"`
	ID     string `json:"id"`
	Digest string `json:"digest"`
}
type Entry struct {
	Label string `json:"label"`
	At    string `json:"at"`
}
type Visit struct {
	Notes string `json:"notes"`
	At    string `json:"at"`
}
type Packet struct {
	Revision int64  `json:"revision"`
	Receipt  string `json:"receipt"`
	URL      string `json:"url"`
}
type Actor struct {
	Username      string `json:"username"`
	Role          string `json:"role"`
	Workspace     string `json:"-"`
	WorkspaceName string `json:"workspace"`
}
type Command struct {
	Username     string
	Password     string
	Action       string
	Title        string
	Installation string
	Due          string
	Notice       string
	Label        string
	Reason       string
	Notes        string
	Status       string
	Receipt      string
	Mode         string
	Revision     int64
	ItemID       int64 `json:"item_id"`
}
type rowReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func readCase(ctx context.Context, q rowReader, workspace string, id int64, lock bool) (Case, error) {
	query := "SELECT data FROM cases WHERE workspace=$1 AND id=$2"
	if lock {
		query += " FOR UPDATE"
	}
	var raw []byte
	if err := q.QueryRow(ctx, query, workspace, id).Scan(&raw); err != nil {
		return Case{}, err
	}
	var c Case
	err := json.Unmarshal(raw, &c)
	return c, err
}
func saveCase(ctx context.Context, tx pgx.Tx, c Case) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE cases SET data=$1 WHERE id=$2", raw, c.ID)
	return err
}
func newCase(ctx context.Context, tx pgx.Tx, workspace string, c Case) (Case, error) {
	err := tx.QueryRow(ctx, "INSERT INTO cases(workspace,data) VALUES ($1,'{}') RETURNING id", workspace).Scan(&c.ID)
	if err != nil {
		return c, err
	}
	c.Reference = fmt.Sprintf("SP-%04d", c.ID)
	c.Status = "open"
	c.Revision = 1
	c.Items = []Item{}
	c.Visits = []Visit{}
	c.Events = []Entry{{"Case registered", stamp()}}
	return c, saveCase(ctx, tx, c)
}
func stamp() string { return time.Now().UTC().Format(time.RFC3339) }
func (c *Case) change(label string) {
	c.Revision++
	c.Events = append([]Entry{{label, stamp()}}, c.Events...)
}
func (c *Case) item(id int64) *Item {
	for i := range c.Items {
		if c.Items[i].ID == id {
			return &c.Items[i]
		}
	}
	return nil
}
func (c Case) ready(acceptedOnly bool) bool {
	found := false
	for _, item := range c.Items {
		if item.Status == "withdrawn" {
			continue
		}
		if item.Status != "accepted" && (acceptedOnly || item.Status != "submitted") {
			return false
		}
		found = true
	}
	return found
}
