package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

//go:embed schema.sql web/index.html web/style.css web/app.js web/product.html
var assets embed.FS

type App struct {
	db     *pgxpool.Pool
	secure bool
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("set DATABASE_URL to a PostgreSQL connection")
	}
	db, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	schema, _ := assets.ReadFile("schema.sql")
	if err = migrate(ctx, db, schema); err != nil {
		return fmt.Errorf("schema: %w", err)
	}
	a := &App{db: db, secure: os.Getenv("SURYA_SECURE_COOKIE") == "1"}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "seed":
			return a.seed(ctx)
		case "worker":
			return a.worker(ctx)
		default:
			return errors.New("choose seed or worker, or omit command to start web")
		}
	}
	listen := os.Getenv("SURYA_LISTEN")
	if listen == "" {
		listen = "127.0.0.1:8000"
	}
	server := &http.Server{Addr: listen, Handler: a.routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 25 * time.Second}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(c)
	}()
	log.Printf("SuryaProof listening on %s", listen)
	err = server.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func migrate(ctx context.Context, db *pgxpool.Pool, schema []byte) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(81463062)"); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, string(schema)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (a *App) seed(ctx context.Context) error {
	if os.Getenv("SURYA_ENABLE_DEMO") != "1" {
		return errors.New("set SURYA_ENABLE_DEMO=1 for synthetic demo seeding")
	}
	password := os.Getenv("SURYA_DEMO_PASSWORD")
	if len(password) < 12 || len(password) > 72 {
		return errors.New("set SURYA_DEMO_PASSWORD to a local demo password of 12–72 bytes")
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, role := range []string{"coordinator", "technician", "reviewer"} {
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO users(username,password,workspace,role) VALUES ($1,$2,'Synthetic installer',$1)
 ON CONFLICT(username) DO UPDATE SET password=excluded.password
 WHERE users.workspace='Synthetic installer' AND users.role=excluded.role AND $3`, role, hash, os.Getenv("SURYA_RESET_DEMO_PASSWORD") == "1"); err != nil {
			return err
		}
	}
	var exists bool
	if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM cases WHERE workspace='Synthetic installer')").Scan(&exists); err != nil {
		return err
	}
	if !exists {
		c, err := newCase(ctx, tx, "Synthetic installer", Case{
			Title: "Inverter shuts down during peak generation", Installation: "Chennai · Demo Rooftop 12",
			Owner: "coordinator", Notice: "Synthetic notice: share visit notes and a current inverter photograph.",
			Due: time.Now().Add(24 * time.Hour).Format(time.RFC3339),
		})
		if err != nil {
			return err
		}
		c.Items = append(c.Items, Item{ID: 1, Label: "Current inverter photograph", Status: "missing"})
		c.Visits = append(c.Visits, Visit{"Checked inverter; follow-up recommended.", stamp()})
		if err = saveCase(ctx, tx, c); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	web, _ := fs.Sub(assets, "web")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(web))))
	for path, page := range productPages {
		mux.HandleFunc("GET "+path, serveProduct(page))
	}
	for _, path := range []string{"/app", "/sign-in", "/sign-up"} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, web, "index.html") })
	}
	mux.HandleFunc("GET /api/session", a.session)
	mux.HandleFunc("POST /api/login", a.login)
	mux.HandleFunc("POST /api/signup", a.signup)
	mux.HandleFunc("POST /api/invites", a.auth(a.invite))
	mux.HandleFunc("POST /api/logout", a.logout)
	mux.HandleFunc("GET /api/cases", a.auth(a.list))
	mux.HandleFunc("POST /api/cases", a.auth(a.create))
	mux.HandleFunc("GET /api/cases/{id}", a.auth(a.detail))
	mux.HandleFunc("POST /api/cases/{id}/action", a.auth(a.action))
	mux.HandleFunc("POST /api/cases/{id}/upload", a.auth(a.upload))
	mux.HandleFunc("POST /api/cases/{id}/draft", a.auth(a.draft))
	mux.HandleFunc("GET /api/cases/{id}/evidence/{key}", a.auth(a.evidence))
	mux.HandleFunc("GET /api/cases/{id}/packet/{revision}", a.auth(a.packet))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		if len(r.URL.Path) > 4 && r.URL.Path[:5] == "/api/" {
			w.Header().Set("Cache-Control", "no-store")
		}
		mux.ServeHTTP(w, r)
	})
}
