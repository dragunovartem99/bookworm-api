package config

import (
	"strings"
	"testing"
)

func setEnv(t *testing.T, values map[string]string) {
	t.Helper()
	for key, value := range values {
		t.Setenv(key, value)
	}
}

func validEnv() map[string]string {
	return map[string]string{
		"PORT":           "50008",
		"DB_PATH":        "./bookworm.db",
		"ALLOWED_ORIGIN": "https://dragunovartem99.github.io, http://localhost:5173",
		"SESSION_SECRET": strings.Repeat("s", 32),
		"LICHESS_URL":    "",
	}
}

func TestLoad(t *testing.T) {
	setEnv(t, validEnv())

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Addr != ":50008" || cfg.LichessURL != "https://lichess.org" {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
	if len(cfg.AllowedOrigins) != 2 || cfg.AllowedOrigins[1] != "http://localhost:5173" {
		t.Errorf("AllowedOrigins = %v", cfg.AllowedOrigins)
	}
}

func TestLoadErrors(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		setEnv(t, map[string]string{
			"PORT": "", "DB_PATH": "", "ALLOWED_ORIGIN": "", "SESSION_SECRET": "",
		})
		_, err := Load()
		if err == nil || !strings.Contains(err.Error(), "SESSION_SECRET") {
			t.Fatalf("err = %v, want missing vars error", err)
		}
	})

	t.Run("bad port", func(t *testing.T) {
		values := validEnv()
		values["PORT"] = "0"
		setEnv(t, values)
		if _, err := Load(); err == nil {
			t.Fatal("port 0 accepted")
		}
	})

	t.Run("short secret", func(t *testing.T) {
		values := validEnv()
		values["SESSION_SECRET"] = "short"
		setEnv(t, values)
		if _, err := Load(); err == nil {
			t.Fatal("short secret accepted")
		}
	})
}
