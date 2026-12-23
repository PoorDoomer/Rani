package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/PoorDoomer/Rani/internal/config"
	"github.com/PoorDoomer/Rani/internal/domain"
	"github.com/PoorDoomer/Rani/internal/staffauth"
	"github.com/PoorDoomer/Rani/internal/store"
)

func usage() {
	fmt.Println(`ranictl — Rani administration CLI
  ranictl migrate
  ranictl staff create --username NAME --role admin|gmod|mod|janitor [--board-scope SLUG]
  ranictl pass issue --url https://rani.bnadm.com --count 10   (requires RANI_PASS_ISSUE_SECRET)`)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(1)
	}
	ctx := context.Background()
	switch os.Args[1] {
	case "migrate":
		if cfg.Driver != "postgres" {
			fmt.Println("memory driver needs no migrations")
			return
		}
		pst, err := store.NewPostgres(ctx, cfg.DatabaseURL)
		if err != nil {
			die(err)
		}
		defer pst.Close()
		if err := pst.Migrate(ctx); err != nil {
			die(err)
		}
		fmt.Println("migrations applied")
	case "staff":
		if len(os.Args) < 3 || os.Args[2] != "create" {
			usage()
			os.Exit(1)
		}
		runStaffCreate(ctx, cfg, os.Args[3:])
	case "pass":
		if len(os.Args) < 3 || os.Args[2] != "issue" {
			usage()
			os.Exit(1)
		}
		runPassIssue(os.Args[3:])
	default:
		usage()
		os.Exit(1)
	}
}

func die(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}

func openStore(ctx context.Context, cfg *config.Config) store.Store {
	if cfg.Driver == "memory" {
		return store.NewMemory()
	}
	pst, err := store.NewPostgres(ctx, cfg.DatabaseURL)
	if err != nil {
		die(err)
	}
	if cfg.AutoMigrate {
		if err := pst.Migrate(ctx); err != nil {
			die(err)
		}
	}
	return pst
}

func runStaffCreate(ctx context.Context, cfg *config.Config, args []string) {
	fs := flag.NewFlagSet("staff create", flag.ExitOnError)
	username := fs.String("username", "", "staff username")
	role := fs.String("role", "mod", "janitor|mod|gmod|admin")
	scope := fs.String("board-scope", "", "optional board slug restriction")
	_ = fs.Parse(args)
	if *username == "" {
		fmt.Fprint(os.Stderr, "username: ")
		sc := bufio.NewScanner(os.Stdin)
		if sc.Scan() {
			*username = strings.TrimSpace(sc.Text())
		}
	}
	if *username == "" {
		die(errors.New("username is required"))
	}
	switch *role {
	case "janitor", "mod", "gmod", "admin":
	default:
		die(errors.New("role must be janitor, mod, gmod or admin"))
	}
	password := os.Getenv("RANI_STAFF_PASSWORD")
	if password == "" {
		fmt.Fprint(os.Stderr, "password (visible; or set RANI_STAFF_PASSWORD): ")
		sc := bufio.NewScanner(os.Stdin)
		if sc.Scan() {
			password = strings.TrimRight(sc.Text(), "\r\n")
		}
	}
	if len(password) < 10 {
		die(errors.New("password must be at least 10 characters"))
	}
	hash, err := staffauth.HashPassword(password)
	if err != nil {
		die(err)
	}
	secret, err := staffauth.GenerateTOTPSecret()
	if err != nil {
		die(err)
	}
	st := openStore(ctx, cfg)
	defer st.Close()
	u := &domain.StaffUser{Username: *username, Role: *role, PasswordHash: hash, TOTPSecret: secret, TOTPEnabled: true, BoardScope: *scope}
	if err := st.CreateStaff(ctx, u); err != nil {
		die(err)
	}
	fmt.Printf("staff account %q (%s) created.\n", *username, *role)
	fmt.Println("Add this TOTP secret to your authenticator NOW (shown once):")
	fmt.Println("  secret:", secret)
	fmt.Println("  otpauth:", staffauth.OtpauthURL("Rani Staff", *username, secret))
}

func runPassIssue(args []string) {
	fs := flag.NewFlagSet("pass issue", flag.ExitOnError)
	baseURL := fs.String("url", "http://127.0.0.1:8080", "Rani base URL")
	count := fs.Int("count", 10, "number of tokens")
	_ = fs.Parse(args)
	secret := os.Getenv("RANI_PASS_ISSUE_SECRET")
	if secret == "" {
		die(errors.New("RANI_PASS_ISSUE_SECRET is required"))
	}
	body, _ := json.Marshal(map[string]int{"count": *count})
	req, _ := http.NewRequest(http.MethodPost, strings.TrimRight(*baseURL, "/")+"/api/v1/passes/issue", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Pass-Issue-Secret", secret)
	cl := &http.Client{Timeout: 30 * time.Second}
	resp, err := cl.Do(req)
	if err != nil {
		die(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		die(fmt.Errorf("server returned %s", resp.Status))
	}
	var out struct {
		Tokens []string `json:"tokens"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		die(err)
	}
	for _, t := range out.Tokens {
		fmt.Println(t)
	}
}
