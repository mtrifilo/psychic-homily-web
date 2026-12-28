package mbreports

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/testutil/netguard"
)

func TestMain(m *testing.M) { os.Exit(netguard.RefuseNonLoopbackNetwork(m)) }

const (
	export      = "20261216-002810"
	goodAddress = "postgresql://postgres:pa%2Fss@abc.proxy.rlwy.net:12345/railway"
)

func variables(project, environment, address string) string {
	return fmt.Sprintf(`{"RAILWAY_PROJECT_NAME":%q,"RAILWAY_ENVIRONMENT_NAME":%q,"DATABASE_PUBLIC_URL":%q}`, project, environment, address)
}

// fake stands in for the child processes.
type fake struct {
	railway    string
	railwayErr error
	stdout     string
	stderr     string
	programErr error
	// failing is the program that programErr is for; empty means each.
	failing string
	calls   []command
}

func (f *fake) run(_ context.Context, c command) ([]byte, []byte, error) {
	f.calls = append(f.calls, c)
	switch c.args[0] {
	case "go":
		return nil, nil, nil
	case "railway":
		return []byte(f.railway), []byte("hint: " + f.railway), f.railwayErr
	}
	if f.failing != "" && filepath.Base(c.args[0]) != f.failing {
		return []byte(f.stdout), []byte(f.stderr), nil
	}
	return []byte(f.stdout), []byte(f.stderr), f.programErr
}

func newReports(t *testing.T, f *fake) *Reports {
	r := New("/source/backend", "/linked", t.TempDir(), t.TempDir())
	r.programs = programs[:1]
	r.run = f.run
	return r
}

func goodFake() *fake {
	return &fake{railway: variables("psychic-homily", "production", goodAddress), stdout: "plan: 3 links\n"}
}

func (f *fake) programs() []command {
	return slices.DeleteFunc(slices.Clone(f.calls), func(c command) bool { return c.args[0] == "go" || c.args[0] == "railway" })
}

func TestRun_WritesOneReportPerExport(t *testing.T) {
	f := goodFake()
	r := newReports(t, f)
	now := time.Date(2026, 12, 26, 11, 0, 0, 0, time.UTC)
	if err := r.Run(context.Background(), "/copy", export, now); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(r.Path(export))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{export, "2026-12-26T11:00:00Z", "backfill-artist-member-edges", "    plan: 3 links"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("the report lacks %q:\n%s", want, raw)
		}
	}
	got := f.programs()
	if len(got) != 1 || !slices.Equal(got[0].args[1:], []string{"--dump", "/copy"}) {
		t.Errorf("programs run: %d", len(got))
	}
	calls := len(f.calls)
	if err := r.Run(context.Background(), "/copy", export, now); err != nil || len(f.calls) != calls {
		t.Errorf("a second run did the work again: %v, %d more calls", err, len(f.calls)-calls)
	}
}

// They succeed or fail together, and each attempt gets a file of its own.
func TestRun_SeveralPrograms(t *testing.T) {
	f := goodFake()
	f.failing, f.programErr = "second", errors.New("exit status 1")
	r := newReports(t, f)
	r.programs = append(slices.Clone(r.programs), program{name: "second", args: func(in inputs) []string { return []string{"--out", in.file} }})
	now := time.Date(2026, 12, 26, 11, 0, 0, 0, time.UTC)
	if err := r.Run(context.Background(), "/copy", export, now); err == nil || !strings.Contains(err.Error(), "second: exit status 1") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Lstat(r.Path(export)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("there is a report: %v", err)
	}
	f.programErr = nil
	if err := r.Run(context.Background(), "/copy", export, now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(r.Path(export))
	if err != nil || !strings.Contains(string(raw), "## backfill-artist-member-edges") || !strings.Contains(string(raw), "## second") {
		t.Errorf("the report holds %q, %v", raw, err)
	}
	ran := f.programs()
	if len(ran) != 4 || filepath.Dir(ran[1].args[2]) != r.Out || ran[1].args[2] == ran[3].args[2] {
		t.Errorf("%d programs ran, or the files are the same", len(ran))
	}
}

// What the program gets passes the real configuration check, and the driver
// reads it as an encrypted session with nothing from the real home.
func TestEnvironment_IsWhatTheProgramNeeds(t *testing.T) {
	db, err := checkAddress(goodAddress)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range db.environment(t.TempDir()) {
		if name, value, _ := strings.Cut(entry, "="); name != "PATH" {
			t.Setenv(name, value)
		}
	}
	if _, err := config.Load(); err != nil {
		t.Errorf("the configuration check: %v", err)
	}
	for _, file := range []string{"passfile=&", "sslcert=&", "sslkey=&", "sslrootcert="} {
		if !strings.Contains(db.address, file) {
			t.Errorf("the address does not turn off %s", file)
		}
	}
	parsed, err := pgconn.ParseConfig(db.address)
	if err != nil {
		t.Fatal("the driver refuses the address")
	}
	if parsed.TLSConfig == nil || len(parsed.TLSConfig.Certificates) != 0 || parsed.TLSConfig.RootCAs != nil || len(parsed.Fallbacks) != 0 {
		t.Error("the session is not encrypted, or takes certificates from somewhere")
	}
	if parsed.RuntimeParams["default_transaction_read_only"] != "on" || parsed.Password != "pa/ss" {
		t.Error("the driver does not read the address as it was meant")
	}
}

func TestRun_ProgramGetsNothingOfOurEnvironment(t *testing.T) {
	t.Setenv("SOME_TOKEN", "precious")
	f := goodFake()
	r := newReports(t, f)
	if err := r.Run(context.Background(), "/copy", export, time.Now()); err != nil {
		t.Fatal(err)
	}
	c := f.programs()[0]
	var names []string
	for _, entry := range c.env {
		name, value, _ := strings.Cut(entry, "=")
		names = append(names, name)
		if name == "DATABASE_URL" && (!strings.Contains(value, "default_transaction_read_only=on") || !strings.Contains(value, "sslmode=require") ||
			!strings.Contains(value, "idle_in_transaction_session_timeout=30min")) {
			t.Error("the session is not read-only, encrypted and limited")
		}
	}
	slices.Sort(names)
	want := []string{"DATABASE_URL", "ENVIRONMENT", "HOME", "INTERNAL_API_SECRET", "JWT_SECRET_KEY", "OAUTH_SECRET_KEY", "PATH", "PGSSLMODE", "SESSION_SECRET", "TMPDIR"}
	if !slices.Equal(names, want) {
		t.Errorf("the program gets %v, want %v", names, want)
	}
	if left, err := os.ReadDir(c.dir); err != nil || len(left) != 0 {
		t.Errorf("it runs where there are files: %v, %v", left, err)
	}
	for _, arg := range c.args {
		if strings.Contains(arg, "rlwy") {
			t.Error("the address is an argument")
		}
	}
}

func TestRun_StopsBeforeTheDatabase(t *testing.T) {
	for name, tc := range map[string]struct {
		railway string
		err     error
		want    string
	}{
		"railway fails":       {variables("psychic-homily", "production", goodAddress), errors.New("exit status 1"), "railway variables failed"},
		"not JSON":            {"please log in", nil, "JSON"},
		"another project":     {variables("other", "production", goodAddress), nil, "the project"},
		"another environment": {variables("psychic-homily", "stage", goodAddress), nil, "the environment"},
		"no address":          {variables("psychic-homily", "production", ""), nil, "plain postgres"},
		"another host":        {variables("psychic-homily", "production", "postgres://u:hunter2@db.example.com/x"), nil, "is not on"},
		"a suffix trick":      {variables("psychic-homily", "production", "postgres://u:hunter2@evil.example/abc.proxy.rlwy.net"), nil, "is not on"},
		"two hosts":           {variables("psychic-homily", "production", "postgres://u:hunter2@evil.example,abc.proxy.rlwy.net/x"), nil, "is not on"},
		"not encrypted":       {variables("psychic-homily", "production", goodAddress+"?sslmode=disable"), nil, "settings"},
		"no password":         {variables("psychic-homily", "production", "postgres://u@abc.proxy.rlwy.net/x"), nil, "no password"},
		"another setting":     {variables("psychic-homily", "production", goodAddress+"?options=-c%20x"), nil, "settings"},
		"a broken address":    {variables("psychic-homily", "production", "postgres://u:hunter2@abc.proxy.rlwy.net:port/x"), nil, "plain postgres"},
	} {
		t.Run(name, func(t *testing.T) {
			f := &fake{railway: tc.railway, railwayErr: tc.err}
			r := newReports(t, f)
			err := r.Run(context.Background(), "/copy", export, time.Now())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to say %q", err, tc.want)
			}
			for _, secret := range []string{"hunter2", "pa%2Fss", "abc.proxy", "db.example"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("the error shows %q", secret)
				}
			}
			if len(f.programs()) != 0 {
				t.Error("a program was run")
			}
			if _, err := os.Lstat(r.Path(export)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("there is a report: %v", err)
			}
		})
	}
}

func TestRun_HidesTheAddress(t *testing.T) {
	leak := "dial abc.proxy.rlwy.net:12345 (10.1.2.3:5432) [64:ff9b::a01]:12345 fd00::7 password pa/ss, " + goodAddress + " \x1b[31mred\n"
	t.Run("in a report", func(t *testing.T) {
		f := goodFake()
		f.stdout, f.stderr = leak, leak
		r := newReports(t, f)
		if err := r.Run(context.Background(), "/copy", export, time.Now()); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(r.Path(export))
		if err != nil {
			t.Fatal(err)
		}
		checkHidden(t, string(raw))
	})
	t.Run("in an error", func(t *testing.T) {
		f := goodFake()
		f.stderr, f.programErr = leak, errors.New("exit status 1")
		r := newReports(t, f)
		err := r.Run(context.Background(), "/copy", export, time.Now())
		if err == nil || !strings.Contains(err.Error(), "password [hidden]") {
			t.Fatalf("err = %v, want the program's own words", err)
		}
		checkHidden(t, err.Error())
		if _, err := os.Lstat(r.Path(export)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a failed run left a report: %v", err)
		}
	})
}

func checkHidden(t *testing.T, text string) {
	t.Helper()
	for _, secret := range []string{"abc.proxy", "12345", "10.1.2.3", "ff9b", "fd00", "pa/ss", "pa%2Fss", "\x1b"} {
		if strings.Contains(text, secret) {
			t.Errorf("it shows %q: %s", secret, text)
		}
	}
}

func TestProduction_PrintsNoAddress(t *testing.T) {
	db, err := checkAddress(goodAddress)
	if err != nil {
		t.Fatal(err)
	}
	checkHidden(t, fmt.Sprintf("%v %+v %#v %s", db, db, db, db))
}

func TestPrograms_AreDryRuns(t *testing.T) {
	for _, p := range programs {
		if err := refuseConfirm(p.args(inputs{dump: "/copy", file: "/out/file"})); err != nil {
			t.Errorf("%s: %v", p.name, err)
		}
		if _, err := os.Stat(filepath.Join("..", "..", "..", "cmd", p.name, "main.go")); err != nil {
			t.Errorf("there is no program %s: %v", p.name, err)
		}
	}
	for _, arg := range []string{"--confirm", "-confirm", "--confirm=true"} {
		if refuseConfirm([]string{"--dump", "x", arg}) == nil {
			t.Errorf("%s was let through", arg)
		}
	}
	f := goodFake()
	r := newReports(t, f)
	r.programs = []program{{name: "writer", args: func(inputs) []string { return []string{"--confirm"} }}}
	if err := r.Run(context.Background(), "/copy", export, time.Now()); err == nil || len(f.programs()) != 0 {
		t.Errorf("a program was run with --confirm: %v", err)
	}
}

func TestRunCommand(t *testing.T) {
	t.Setenv("SOME_TOKEN", "precious")
	out, _, err := runCommand(context.Background(), command{dir: t.TempDir(), args: []string{"/usr/bin/env"}, env: []string{"A=b"}})
	if err != nil || string(out) != "A=b\n" {
		t.Errorf("the program saw %q, %v", out, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, _, err := runCommand(ctx, command{args: []string{"/bin/sleep", "30"}}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the time limit", err)
	}
}
