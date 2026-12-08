package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"log"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/signintech/gopdf"
	"golang.org/x/image/font/gofont/goregular"
)

func (a *App) worker(ctx context.Context) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return nil
		}
		worked, err := a.processExport(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("worker will retry: %T", err)
		}
		if worked && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (a *App) processExport(ctx context.Context) (bool, error) {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var revision, caseID int64
	var attempts int
	var snapshot []byte
	err = tx.QueryRow(ctx, `SELECT case_id,revision,snapshot,attempts FROM exports
 WHERE NOT done AND NOT failed ORDER BY case_id,revision LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&caseID, &revision, &snapshot, &attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var c Case
	if err = json.Unmarshal(snapshot, &c); err != nil {
		return false, err
	}
	pdf, renderErr := render(ctx, tx, c)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if renderErr != nil && attempts < 2 {
		if _, err = tx.Exec(ctx, "UPDATE exports SET attempts=attempts+1 WHERE case_id=$1 AND revision=$2", caseID, revision); err != nil {
			return false, err
		}
		return false, tx.Commit(ctx)
	}

	if renderErr == nil {
		_, err = tx.Exec(ctx, "UPDATE exports SET content=$1,done=true,attempts=attempts+1 WHERE case_id=$2 AND revision=$3", pdf, caseID, revision)
	} else {
		_, err = tx.Exec(ctx, "UPDATE exports SET failed=true,attempts=attempts+1 WHERE case_id=$1 AND revision=$2", caseID, revision)
	}
	if err != nil {
		return false, err
	}
	var currentRaw []byte
	if err = tx.QueryRow(ctx, "SELECT data FROM cases WHERE id=$1 FOR UPDATE", caseID).Scan(&currentRaw); err != nil {
		return false, err
	}
	var current Case
	if err = json.Unmarshal(currentRaw, &current); err != nil {
		return false, err
	}
	if current.Status == "queued" && current.ExportRevision == revision {
		if renderErr == nil {
			current.Status = "exported"
			current.change("Reviewed packet ready")
		} else {
			current.Status = "approved"
			current.change("PDF generation failed. Retry from the case.")
		}
		if err = saveCase(ctx, tx, current); err != nil {
			return false, err
		}
	}
	return true, tx.Commit(ctx)
}

func render(ctx context.Context, tx pgx.Tx, c Case) ([]byte, error) {
	pdf := gopdf.GoPdf{}
	pdf.Start(gopdf.Config{PageSize: *gopdf.PageSizeA4})
	if err := pdf.AddTTFFontData("Go", goregular.TTF); err != nil {
		return nil, err
	}
	pdf.AddPage()
	if err := pdf.SetFont("Go", "", 11); err != nil {
		return nil, err
	}
	y := 50.0
	line := func(text string) error {
		for _, paragraph := range strings.Split(text, "\n") {
			lines, err := pdf.SplitTextWithWordWrap(paragraph, 490)
			if err != nil {
				return err
			}
			for _, v := range lines {
				if y > 790 {
					pdf.AddPage()
					y = 50
				}
				pdf.SetXY(48, y)
				if err = pdf.Cell(nil, v); err != nil {
					return err
				}
				y += 18
			}
		}
		y += 9
		return nil
	}
	due := c.Due
	if due == "" {
		due = "Unconfirmed"
	}
	for _, text := range []string{
		fmt.Sprintf("SURYAPROOF | %s | Reviewed revision %d", c.Reference, c.Revision),
		c.Title, "Installation: " + c.Installation, "Notice deadline: " + due, c.Notice,
		"Service visits",
	} {
		if err := line(text); err != nil {
			return nil, err
		}
	}
	for _, v := range c.Visits {
		if err := line(v.At + " " + v.Notes); err != nil {
			return nil, err
		}
	}
	if err := line("Reviewed evidence"); err != nil {
		return nil, err
	}
	for _, item := range c.Items {
		if item.Status != "accepted" || item.Evidence == nil {
			continue
		}
		e := item.Evidence
		var data []byte
		if err := tx.QueryRow(ctx, "SELECT content FROM evidence WHERE case_id=$1 AND id=$2", c.ID, e.ID).Scan(&data); err != nil {
			return nil, err
		}
		if digest(data) != e.Digest {
			return nil, errors.New("evidence digest mismatch")
		}
		config, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		scale := min(400/float64(config.Width), 245/float64(config.Height))
		width, height := scale*float64(config.Width), scale*float64(config.Height)
		if y+height+86 > 790 {
			pdf.AddPage()
			y = 50
		}
		if err = line(item.Label + " — " + e.Name + "\nSHA-256: " + e.Digest); err != nil {
			return nil, err
		}
		holder, err := gopdf.ImageHolderByBytes(data)
		if err != nil {
			return nil, err
		}
		if err = pdf.ImageByHolder(holder, 48, y, &gopdf.Rect{W: width, H: height}); err != nil {
			return nil, err
		}
		y += height + 20
	}
	if err := line("Prepared for manual filing. This packet does not confirm submission."); err != nil {
		return nil, err
	}
	return pdf.GetBytesPdfReturnErr()
}
