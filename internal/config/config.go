// Package config loads Rani runtime configuration from environment variables.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Env              string
	ListenAddr       string
	BaseURL          string
	Driver           string
	DatabaseURL      string
	AutoMigrate      bool
	DataDir          string
	StaticDir        string
	TemplatesDir     string
	MediaSecret      string
	IPSecret         string
	SessionSecret    string
	CSRFSecret       string
	TripcodeSecret   string
	DeleteSecret     string
	PoWSecret        string
	CaptchaSecret    string
	StaffSecret      string
	PassIssueSecret  string
	BoardDailyKey    string
	OIDCIssuer       string
	OIDCClientID     string
	OIDCClientSecret string
	OIDCRedirectURI  string
	OIDCScopes       string
	MediaMaxBytes    int64
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func randomSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("config: crypto/rand failed")
	}
	return hex.EncodeToString(b)
}

func secretOrRandom(key string, prod bool, missing *[]string) string {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" || v == "change-me" {
		if prod {
			*missing = append(*missing, key)
		}
		return randomSecret()
	}
	return v
}

// Load reads configuration. With RANI_ENV=development (default) missing secrets
// are generated ephemerally; in production they are mandatory.
func Load() (*Config, error) {
	prod := strings.EqualFold(env("RANI_ENV", "development"), "production")
	c := &Config{
		Env:              env("RANI_ENV", "development"),
		ListenAddr:       env("RANI_LISTEN_ADDR", ":8080"),
		BaseURL:          strings.TrimRight(env("RANI_BASE_URL", "http://localhost:8080"), "/"),
		Driver:           strings.ToLower(env("RANI_DRIVER", "memory")),
		DatabaseURL:      strings.TrimSpace(os.Getenv("RANI_DATABASE_URL")),
		AutoMigrate:      env("RANI_AUTO_MIGRATE", "true") == "true",
		DataDir:          env("RANI_DATA_DIR", "./data"),
		StaticDir:        env("RANI_STATIC_DIR", "web/static"),
		TemplatesDir:     env("RANI_TEMPLATES_DIR", "web/templates"),
		OIDCIssuer:       strings.TrimSpace(os.Getenv("RANI_OIDC_ISSUER")),
		OIDCClientID:     strings.TrimSpace(os.Getenv("RANI_OIDC_CLIENT_ID")),
		OIDCClientSecret: strings.TrimSpace(os.Getenv("RANI_OIDC_CLIENT_SECRET")),
		OIDCRedirectURI:  strings.TrimSpace(os.Getenv("RANI_OIDC_REDIRECT_URI")),
		OIDCScopes:       env("RANI_OIDC_SCOPES", "openid profile email"),
		MediaMaxBytes:    8 << 20,
	}
	if v := strings.TrimSpace(os.Getenv("RANI_MEDIA_MAX_BYTES")); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			c.MediaMaxBytes = n
		}
	}
	var missing []string
	c.MediaSecret = secretOrRandom("RANI_MEDIA_SECRET", prod, &missing)
	c.IPSecret = secretOrRandom("RANI_IP_SECRET", prod, &missing)
	c.SessionSecret = secretOrRandom("RANI_SESSION_SECRET", prod, &missing)
	c.CSRFSecret = secretOrRandom("RANI_CSRF_SECRET", prod, &missing)
	c.TripcodeSecret = secretOrRandom("RANI_TRIPCODE_SECRET", prod, &missing)
	c.DeleteSecret = secretOrRandom("RANI_DELETE_SECRET", prod, &missing)
	c.PoWSecret = secretOrRandom("RANI_POW_SECRET", prod, &missing)
	c.CaptchaSecret = secretOrRandom("RANI_CAPTCHA_SECRET", prod, &missing)
	c.StaffSecret = secretOrRandom("RANI_STAFF_SESSION_SECRET", prod, &missing)
	c.PassIssueSecret = secretOrRandom("RANI_PASS_ISSUE_SECRET", prod, &missing)
	c.BoardDailyKey = secretOrRandom("RANI_BOARD_DAILY_SECRET", prod, &missing)

	if prod && len(missing) > 0 {
		return nil, fmt.Errorf("missing production secrets: %s", strings.Join(missing, ", "))
	}
	if c.Driver != "memory" && c.Driver != "postgres" {
		return nil, errors.New("RANI_DRIVER must be 'postgres' or 'memory'")
	}
	if c.Driver == "postgres" && c.DatabaseURL == "" {
		return nil, errors.New("RANI_DATABASE_URL is required when RANI_DRIVER=postgres")
	}
	return c, nil
}

func (c *Config) IsProd() bool { return strings.EqualFold(c.Env, "production") }
