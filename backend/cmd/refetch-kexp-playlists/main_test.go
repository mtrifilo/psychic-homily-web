package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeEnvFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env.test")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadNamedEnv(t *testing.T) {
	t.Run("the file's DATABASE_URL wins over an exported one", func(t *testing.T) {
		t.Setenv("DATABASE_URL", "postgres://shell-host/shelldb")
		path := writeEnvFile(t, "DATABASE_URL=postgres://file-host/filedb\n")
		if err := loadNamedEnv(path); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := os.Getenv("DATABASE_URL"); got != "postgres://file-host/filedb" {
			t.Fatalf("DATABASE_URL = %q, want the file's", got)
		}
	})
	t.Run("a file with no DATABASE_URL is refused", func(t *testing.T) {
		t.Setenv("DATABASE_URL", "postgres://shell-host/shelldb")
		path := writeEnvFile(t, "ENVIRONMENT=development\n")
		err := loadNamedEnv(path)
		if err == nil || !strings.Contains(err.Error(), "sets no DATABASE_URL") {
			t.Fatalf("error = %v, want a refusal naming DATABASE_URL", err)
		}
		if got := os.Getenv("DATABASE_URL"); got != "postgres://shell-host/shelldb" {
			t.Fatalf("DATABASE_URL = %q, want it untouched", got)
		}
	})
	t.Run("a missing file is refused", func(t *testing.T) {
		err := loadNamedEnv(filepath.Join(t.TempDir(), "absent.env"))
		if err == nil || !strings.Contains(err.Error(), "could not be read or parsed") {
			t.Fatalf("error = %v, want a read refusal", err)
		}
	})
	t.Run("a parse error does not quote the file", func(t *testing.T) {
		t.Setenv("DATABASE_URL", "postgres://shell-host/shelldb")
		path := writeEnvFile(t, "DATABASE_URL=postgres://u:hunter2secret@h/db\nTOKEN=\"hunter2secret\n")
		err := loadNamedEnv(path)
		if err == nil {
			t.Fatal("want an error for an unterminated quoted value")
		}
		if strings.Contains(err.Error(), "hunter2secret") {
			t.Fatalf("error %q quotes the file's contents", err)
		}
	})
}

func TestRedactDBHost(t *testing.T) {
	cases := map[string]string{
		"postgres://user:pass@db.example:5432/app?sslmode=disable": "db.example:5432/app",
		"postgres://user:pass@db.example:5432":                     "db.example:5432",
		"host=db.example password=pass dbname=app":                 "(unparseable)",
	}
	for raw, want := range cases {
		if got := redactDBHost(raw); got != want {
			t.Errorf("redactDBHost(%q) = %q, want %q", raw, got, want)
		}
	}
}

type recordingTransport struct{ calls int }

func (r *recordingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	r.calls++
	return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
}

func TestLoopbackOnlyTransport(t *testing.T) {
	base := &recordingTransport{}
	client := &http.Client{Transport: loopbackOnly{base: base}}

	resp, err := client.Get("http://127.0.0.1:9/v2/plays/")
	if err != nil {
		t.Fatalf("loopback request refused: %v", err)
	}
	_ = resp.Body.Close()
	if base.calls != 1 {
		t.Fatalf("base transport calls = %d, want 1", base.calls)
	}

	for _, u := range []string{"https://api.kexp.org/v2/plays/", "http://localhost:9/v2/plays/"} {
		resp, err := client.Get(u)
		if err == nil {
			_ = resp.Body.Close()
			t.Fatalf("request to %s was sent", u)
		}
		if !strings.Contains(err.Error(), "only loopback hosts are reached") {
			t.Fatalf("error = %v, want the loopback refusal", err)
		}
	}
	if base.calls != 1 {
		t.Fatalf("base transport calls = %d, want no call for refused hosts", base.calls)
	}
}
