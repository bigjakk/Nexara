package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func setRequiredEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DATABASE_URL", "postgres://user:pass@localhost:5432/testdb")
	t.Setenv("JWT_SECRET", "test-jwt-secret-at-least-16-chars")
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
}

func TestLoad_Defaults(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.APIPort != 8080 {
		t.Errorf("APIPort = %d, want 8080", cfg.APIPort)
	}
	if cfg.LogLevel != "info" {
		t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, "info")
	}
	if cfg.RedisURL != "redis://localhost:6379" {
		t.Errorf("RedisURL = %q, want %q", cfg.RedisURL, "redis://localhost:6379")
	}
	if cfg.RateLimitMax != 600 {
		t.Errorf("RateLimitMax = %d, want 600", cfg.RateLimitMax)
	}
	if cfg.RateLimitExpiration != time.Minute {
		t.Errorf("RateLimitExpiration = %v, want 1m", cfg.RateLimitExpiration)
	}
	if cfg.CORSAllowOrigins != "" {
		t.Errorf("CORSAllowOrigins = %q, want empty (operator must opt in to a public origin)", cfg.CORSAllowOrigins)
	}
	if cfg.AccessTokenTTL != 15*time.Minute {
		t.Errorf("AccessTokenTTL = %v, want 15m", cfg.AccessTokenTTL)
	}
	if cfg.RefreshTokenTTL != 168*time.Hour {
		t.Errorf("RefreshTokenTTL = %v, want 168h", cfg.RefreshTokenTTL)
	}
	if len(cfg.TrustedProxies) != 0 {
		t.Errorf("TrustedProxies = %v, want empty (XFF must be untrusted by default)", cfg.TrustedProxies)
	}
	if cfg.ProxyHeader != "X-Forwarded-For" {
		t.Errorf("ProxyHeader = %q, want %q", cfg.ProxyHeader, "X-Forwarded-For")
	}
}

func TestLoad_CustomValues(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("API_PORT", "9090")
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("RATE_LIMIT_MAX", "200")
	t.Setenv("RATE_LIMIT_EXPIRATION", "5m")
	t.Setenv("CORS_ALLOW_ORIGINS", "http://localhost:3000,http://localhost:5173")
	t.Setenv("TRUSTED_PROXIES", "127.0.0.1,10.0.0.0/8")
	t.Setenv("PROXY_HEADER", "X-Real-IP")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.APIPort != 9090 {
		t.Errorf("APIPort = %d, want 9090", cfg.APIPort)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, "debug")
	}
	if cfg.RateLimitMax != 200 {
		t.Errorf("RateLimitMax = %d, want 200", cfg.RateLimitMax)
	}
	if cfg.RateLimitExpiration != 5*time.Minute {
		t.Errorf("RateLimitExpiration = %v, want 5m", cfg.RateLimitExpiration)
	}
	if cfg.CORSAllowOrigins != "http://localhost:3000,http://localhost:5173" {
		t.Errorf("CORSAllowOrigins = %q", cfg.CORSAllowOrigins)
	}
	if len(cfg.TrustedProxies) != 2 || cfg.TrustedProxies[0] != "127.0.0.1" || cfg.TrustedProxies[1] != "10.0.0.0/8" {
		t.Errorf("TrustedProxies = %v, want [127.0.0.1, 10.0.0.0/8]", cfg.TrustedProxies)
	}
	if cfg.ProxyHeader != "X-Real-IP" {
		t.Errorf("ProxyHeader = %q, want %q", cfg.ProxyHeader, "X-Real-IP")
	}
}

// TestLoad_CompressionEnabled pins the COMPRESSION_ENABLED env var end to end:
// that it defaults on, and that the name actually binds to the field.
//
// The second half is the point. A Config field is read through its envconfig
// tag and nothing else, so a single dropped letter in that tag leaves the
// field sitting at its default forever — the operator's off switch does
// nothing, silently, and no compile error or lint rule notices. Asserting only
// the default would pass against exactly that bug.
func TestLoad_CompressionEnabled(t *testing.T) {
	t.Run("defaults on", func(t *testing.T) {
		setRequiredEnv(t)

		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error: %v", err)
		}
		if !cfg.CompressionEnabled {
			t.Error("CompressionEnabled = false with COMPRESSION_ENABLED unset, want true")
		}
	})

	t.Run("env var turns it off", func(t *testing.T) {
		setRequiredEnv(t)
		t.Setenv("COMPRESSION_ENABLED", "false")

		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error: %v", err)
		}
		if cfg.CompressionEnabled {
			t.Error("CompressionEnabled = true with COMPRESSION_ENABLED=false — the env var is not " +
				"bound to the field; check the envconfig tag spelling")
		}
	})
}

func TestLoad_TaskHistoryRetention(t *testing.T) {
	t.Run("defaults to 30 days", func(t *testing.T) {
		setRequiredEnv(t)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error: %v", err)
		}
		if cfg.TaskHistoryRetention != defaultTaskHistoryRetention {
			t.Errorf("TaskHistoryRetention = %v, want %v", cfg.TaskHistoryRetention, defaultTaskHistoryRetention)
		}
	})

	// Pins the tag and the named constant together: the `default:` struct tag is
	// what envconfig actually reads, and nothing else would notice the two
	// drifting apart.
	t.Run("default tag matches the constant", func(t *testing.T) {
		field, ok := reflect.TypeOf(Config{}).FieldByName("TaskHistoryRetention")
		if !ok {
			t.Fatal("Config has no TaskHistoryRetention field")
		}
		tag := field.Tag.Get("default")
		got, err := time.ParseDuration(tag)
		if err != nil {
			t.Fatalf("default tag %q is not a duration: %v", tag, err)
		}
		if got != defaultTaskHistoryRetention {
			t.Errorf("default tag = %v, constant = %v", got, defaultTaskHistoryRetention)
		}
	})

	t.Run("honors a positive override", func(t *testing.T) {
		setRequiredEnv(t)
		t.Setenv("TASK_HISTORY_RETENTION", "72h")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error: %v", err)
		}
		if cfg.TaskHistoryRetention != 72*time.Hour {
			t.Errorf("TaskHistoryRetention = %v, want 72h", cfg.TaskHistoryRetention)
		}
	})

	// Zero or negative would make the sweep delete all finished task history each
	// tick; validate() must clamp it back to the safe default.
	for _, v := range []string{"0", "0s", "-1h"} {
		t.Run("clamps non-positive "+v, func(t *testing.T) {
			setRequiredEnv(t)
			t.Setenv("TASK_HISTORY_RETENTION", v)
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error: %v", err)
			}
			if cfg.TaskHistoryRetention != defaultTaskHistoryRetention {
				t.Errorf("TaskHistoryRetention = %v, want clamp to %v", cfg.TaskHistoryRetention, defaultTaskHistoryRetention)
			}
		})
	}
}

// A negative OBJECT_OBSERVE_INTERVAL would turn the observer off without a word;
// it stops startup, as an unreadable one does. 0 is the off switch. Not
// parallel: t.Setenv.
func TestLoad_ObjectObserveInterval(t *testing.T) {
	for v, wantErr := range map[string]bool{"-1m": true, "0": false} {
		t.Run(v, func(t *testing.T) {
			setRequiredEnv(t)
			t.Setenv("OBJECT_OBSERVE_INTERVAL", v)
			if _, err := Load(); (err != nil) != wantErr {
				t.Fatalf("Load() error = %v, want an error: %v", err, wantErr)
			}
		})
	}
}

func TestLoad_SecureCookies(t *testing.T) {
	t.Run("defaults to auto", func(t *testing.T) {
		setRequiredEnv(t)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error: %v", err)
		}
		if cfg.SecureCookies != "auto" {
			t.Errorf("SecureCookies = %q, want auto", cfg.SecureCookies)
		}
	})
	for _, v := range []string{"always", "never", "AUTO", " Always "} {
		t.Run("honors/normalizes "+v, func(t *testing.T) {
			setRequiredEnv(t)
			t.Setenv("SECURE_COOKIES", v)
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error: %v", err)
			}
			want := map[string]string{"always": "always", "never": "never", "AUTO": "auto", " Always ": "always"}[v]
			if cfg.SecureCookies != want {
				t.Errorf("SecureCookies(%q) = %q, want %q", v, cfg.SecureCookies, want)
			}
		})
	}
	t.Run("invalid falls back to auto", func(t *testing.T) {
		setRequiredEnv(t)
		t.Setenv("SECURE_COOKIES", "yes-please")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error: %v", err)
		}
		if cfg.SecureCookies != "auto" {
			t.Errorf("SecureCookies = %q, want clamp to auto", cfg.SecureCookies)
		}
	})
}

func TestLoad_MissingDatabaseURL(t *testing.T) {
	// Only set some required vars, omit DATABASE_URL.
	t.Setenv("JWT_SECRET", "test")
	t.Setenv("ENCRYPTION_KEY", "test")
	os.Unsetenv("DATABASE_URL")

	_, err := Load()
	if err == nil {
		t.Fatal("Load() should fail when DATABASE_URL is missing")
	}
}

func TestLoad_MissingJWTSecret(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("ENCRYPTION_KEY", "test")
	os.Unsetenv("JWT_SECRET")

	_, err := Load()
	if err == nil {
		t.Fatal("Load() should fail when JWT_SECRET is missing")
	}
}

func TestLoad_MissingEncryptionKey(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("JWT_SECRET", "test")
	os.Unsetenv("ENCRYPTION_KEY")

	_, err := Load()
	if err == nil {
		t.Fatal("Load() should fail when ENCRYPTION_KEY is missing")
	}
}

// A setting's NAME_FILE gives its value, less one trailing newline (Docker secrets), and both
// spellings at once, an empty file or a missing one refuse to start. Not parallel: it sets
// the process environment.
func TestLoad_SecretFiles(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	dir := t.TempDir()
	file := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, tc := range []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{"every secret from a file, the compose file's empty variables beside them", map[string]string{
			"DATABASE_URL": "", "DATABASE_URL_FILE": file("db", "postgres://nexara:pw@db.example.com:5432/nexara\n"),
			"REDIS_URL": "", "REDIS_URL_FILE": file("redis", "redis://redis.example.com:6379/0"),
			"JWT_SECRET": "", "JWT_SECRET_FILE": file("jwt", "a-jwt-secret-of-sixteen-or-more\r\n"),
			"ENCRYPTION_KEY": "", "ENCRYPTION_KEY_FILE": file("key", key+"\n"),
		}, ""},
		{"both set", map[string]string{"JWT_SECRET_FILE": file("jwt2", "a-jwt-secret-of-sixteen-or-more")}, "both set"},
		{"an empty file", map[string]string{"JWT_SECRET": "", "JWT_SECRET_FILE": file("empty", "\n")}, "empty file"},
		{"a missing file", map[string]string{"JWT_SECRET": "", "JWT_SECRET_FILE": filepath.Join(dir, "none")}, "JWT_SECRET_FILE"},
		{"no database URL either way", map[string]string{"DATABASE_URL": ""}, "DATABASE_URL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setRequiredEnv(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			cfg, err := Load()
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("Load() error = %v, want one saying %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error: %v", err)
			}
			got := []string{cfg.DatabaseURL, cfg.RedisURL, cfg.JWTSecret, cfg.EncryptionKey}
			want := []string{"postgres://nexara:pw@db.example.com:5432/nexara", "redis://redis.example.com:6379/0", "a-jwt-secret-of-sixteen-or-more", key}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("settings read %q, want %q", got, want)
			}
		})
	}
}

// LoadForCommand takes the JWT secret from the secrets file the server wrote, and never
// writes one: run as root by docker exec, it would leave a file the server cannot read.
// Not parallel: it sets the process environment.
func TestLoadForCommand_ReadsTheSecretsFileAndWritesNone(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stored bool
	}{{"the server's secrets file", true}, {"no secrets file", false}} {
		stored := tc.stored
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("DATABASE_URL", "postgres://user:pass@localhost:5432/testdb")
			t.Setenv("JWT_SECRET", "")
			t.Setenv("ENCRYPTION_KEY", "")
			t.Setenv("DATA_DIR", dir)
			path := filepath.Join(dir, secretsFileName)
			want := ""
			if stored {
				want = "a-stored-jwt-secret-of-sixteen-or-more"
				if err := os.WriteFile(path, []byte(`{"jwt_secret":"`+want+`"}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := LoadForCommand()
			if err != nil {
				t.Fatalf("LoadForCommand: %v", err)
			}
			if cfg.JWTSecret != want {
				t.Errorf("JWTSecret = %q, want %q", cfg.JWTSecret, want)
			}
			if _, err := os.Stat(path); stored == os.IsNotExist(err) {
				t.Errorf("the secrets file exists: %t, want %t (stat: %v)", !os.IsNotExist(err), stored, err)
			}
		})
	}
}

// Shown is what a support bundle prints: every setting by name, and no secret.
func TestShown(t *testing.T) {
	t.Parallel()
	c := &Config{
		DatabaseURL: "postgres://nexara:hunter2@db/nexara", RedisURL: "redis://:hunter2@redis", JWTSecret: "hunter2", EncryptionKey: "",
		LogLevel: "info", LogRetention: "all", TrustedProxies: []string{"127.0.0.1", "10.0.0.0/8"}, WSPingInterval: 25 * time.Second, CompressionEnabled: true,
	}
	got := c.Shown()
	for name, want := range map[string]string{
		"DATABASE_URL": "(set)", "REDIS_URL": "(set)", "JWT_SECRET": "(set)", "ENCRYPTION_KEY": "",
		"LOG_LEVEL": "info", "LOG_RETENTION": "all", "TRUSTED_PROXIES": "127.0.0.1,10.0.0.0/8", "WS_PING_INTERVAL": "25s", "COMPRESSION_ENABLED": "true",
	} {
		if got[name] != want {
			t.Errorf("%s = %q, want %q", name, got[name], want)
		}
	}
}

func TestLogFiles(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		value   string
		keep    bool
		keepFor time.Duration
		wantErr bool
	}{
		{"all", true, 0, false}, {"", true, 0, false}, {" ALL ", true, 0, false},
		{"720h", true, 720 * time.Hour, false}, {"0", false, 0, false},
		{"30d", false, 0, true}, {"-1h", false, 0, true}, {"5m", false, 0, true}, {"forever", false, 0, true},
	} {
		keep, keepFor, err := (&Config{LogRetention: tc.value}).LogFiles()
		if keep != tc.keep || keepFor != tc.keepFor || (err != nil) != tc.wantErr {
			t.Errorf("%q = %v, %v, %v, want %v, %v, error %v", tc.value, keep, keepFor, err, tc.keep, tc.keepFor, tc.wantErr)
		}
	}
}
