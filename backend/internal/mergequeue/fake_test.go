package mergequeue

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"psychic-homily-backend/internal/testutil/netguard"
)

// The tests run the real scripts/merge-batch.sh and the real git against a
// bare repository in a temporary folder. gh, sleep and, off macOS, lockf are
// this test binary under another name; what they know is one JSON file.
func TestMain(m *testing.M) {
	switch filepath.Base(os.Args[0]) {
	case "gh":
		os.Exit(fakeGH(os.Args[1:]))
	case "sleep":
		time.Sleep(20 * time.Millisecond)
		os.Exit(0)
	case "lockf":
		os.Exit(fakeLockf(os.Args[1:]))
	}
	os.Exit(netguard.RefuseNonLoopbackNetwork(m))
}

const fakeOwner = "example"

type fakePR struct {
	Number  int
	State   string
	Title   string
	Body    string
	Draft   bool
	Fork    bool
	Base    string
	Branch  string
	Head    string
	Checks  []Check
	Merged  string
	Said    []string
	History []string // the descriptions of its marks, oldest first
}

type fakeStatus struct {
	State, Description, Creator string
	CreatedAt                   time.Time
}

type fakeRun struct {
	ID         int64  `json:"id"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Commit     string `json:"head_sha"`
	Started    bool   `json:"started"`
	Attempt    int    `json:"run_attempt"`
}

type fakeHub struct {
	PRs      map[int]*fakePR
	Statuses map[string]*fakeStatus
	Runs     []fakeRun
	Next     int
	// Bad lists sets of pull requests that fail the checks once all of them are
	// in main or the batch. FailWith is GitHub's word for that failure.
	Bad      [][]int
	FailWith string
	// AtPoll happens when a batch's checks are first read: "<word> <number>".
	AtPoll string
	// Pending keeps the checks of a batch from ending.
	Pending bool
	Down    bool
	// LostAnswers is how many of the next marks are set, but look failed.
	LostAnswers int
	// LostChecks is how many of the next looks at checks fail.
	LostChecks int
	// LostMarks is how many of the next marks GitHub fails to take.
	LostMarks int
	Batches   [][]int
	Calls     []string
}

func hubPath() string { return filepath.Join(os.Getenv("FAKE_DIR"), "hub.json") }

// withHub changes the shared file under a lock.
func withHub(change func(h *fakeHub) error) error {
	f, err := os.OpenFile(hubPath()+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	raw, err := os.ReadFile(hubPath())
	if err != nil {
		return err
	}
	h := &fakeHub{}
	if err := json.Unmarshal(raw, h); err != nil {
		return err
	}
	result := change(h)
	raw, err = json.Marshal(h)
	if err != nil {
		return err
	}
	// The queue kills what hangs, and that can be this process. A rename leaves
	// the old file or the new one, never half of it.
	next := hubPath() + ".next"
	if err := os.WriteFile(next, raw, 0o600); err != nil {
		return err
	}
	return errors.Join(result, os.Rename(next, hubPath()))
}

func fakeLockf(args []string) int {
	how := syscall.LOCK_EX
	if slices.Contains(args, "-t") {
		how |= syscall.LOCK_NB
	}
	fd, err := strconv.Atoi(args[len(args)-1])
	if err != nil || syscall.Flock(fd, how) != nil {
		return 75
	}
	return 0
}

// fakeGH answers the calls of merge-batch.sh and of this package.
func fakeGH(args []string) int {
	value := func(flag string) string {
		if i := slices.Index(args, flag); i >= 0 {
			return args[i+1]
		}
		return ""
	}
	field := func(name string) string {
		for _, a := range args {
			if v, ok := strings.CutPrefix(a, name+"="); ok {
				return v
			}
		}
		return ""
	}
	stdin := ""
	if slices.Contains(args, "--body-file") {
		raw, _ := io.ReadAll(os.Stdin)
		stdin = string(raw)
	}
	var answer any
	status := 0
	err := withHub(func(h *fakeHub) error {
		h.Calls = append(h.Calls, strings.Join(args, " "))
		if h.Down {
			return errors.New("the network is down")
		}
		number := func() int {
			n, _ := strconv.Atoi(args[2])
			return n
		}
		switch command := args[0] + " " + args[1]; {
		case command == "repo view":
			answer = map[string]string{"nameWithOwner": fakeOwner + "/fixture"}
		case strings.HasSuffix(command, "/protection"):
			answer = json.RawMessage(`{"required_status_checks":{"contexts":["Lint","Build"]}}`)
		case command == "api graphql":
			answer = h.graphql(field("query"))
		case strings.Contains(command, "/statuses/"):
			if h.LostMarks > 0 {
				h.LostMarks--
				return errors.New("a time out")
			}
			sha := args[1][strings.LastIndex(args[1], "/")+1:]
			h.mark(sha, field("description"), fakeOwner)
			h.Statuses[sha].State = field("state")
			if h.LostAnswers > 0 {
				h.LostAnswers--
				return errors.New("a time out")
			}
			answer = map[string]any{"creator": map[string]string{"login": fakeOwner}}
		case strings.Contains(command, "/ci.yml/runs?"):
			answer = map[string]any{"workflow_runs": h.Runs}
		case strings.Contains(command, "/jobs?"), command == "run view":
			answer = map[string]any{"jobs": []any{map[string]any{"steps": h.steps(args)}}}
		case command == "run list":
			rows := []any{}
			for _, r := range h.Runs {
				rows = append(rows, map[string]any{"databaseId": r.ID, "status": r.Status, "conclusion": r.Conclusion, "attempt": r.Attempt})
			}
			answer = rows
		case command == "pr list":
			rows := []any{}
			for _, p := range h.PRs {
				if p.State == "OPEN" {
					rows = append(rows, p.view())
				}
			}
			answer = rows
		case command == "pr view":
			p := h.PRs[number()]
			if p == nil {
				return errors.New("no such pull request")
			}
			answer = p.view()
		case command == "pr checks":
			if h.LostChecks > 0 {
				h.LostChecks--
				return errors.New("a time out")
			}
			checks := h.checks(number())
			if s := h.Statuses[h.PRs[number()].Head]; s != nil {
				bucket := map[string]string{"success": "pass", "pending": "pending"}[s.State]
				checks = append(checks, Check{MarkContext, cmp.Or(bucket, "fail"), strings.ToUpper(s.State)})
			}
			answer = checks
			if slices.ContainsFunc(checks, func(c Check) bool { return c.Bucket != "pass" }) {
				status = 8
			}
		case command == "pr create":
			h.Next++
			branch := value("--head")
			h.PRs[h.Next] = &fakePR{Number: h.Next, State: "OPEN", Title: value("--title"), Base: "main", Branch: branch, Head: remoteGit("rev-parse", "refs/heads/"+branch)}
			remoteGit("update-ref", fmt.Sprintf("refs/pull/%d/head", h.Next), h.PRs[h.Next].Head)
			var in []int
			for _, m := range regexp.MustCompile(`(?m)^- #(\d+)$`).FindAllStringSubmatch(stdin, -1) {
				n, _ := strconv.Atoi(m[1])
				in = append(in, n)
			}
			h.Batches = append(h.Batches, in)
			fmt.Printf("https://github.com/example/fixture/pull/%d\n", h.Next)
		case command == "pr close":
			h.PRs[number()].State = "CLOSED"
			fmt.Fprintf(os.Stderr, "✓ Closed pull request example/fixture#%d (Batch)\n", number())
		case command == "pr comment":
			p := h.PRs[number()]
			p.Said = append(p.Said, stdin)
		case command == "pr merge":
			return h.merge(h.PRs[number()], value("--match-head-commit"))
		default:
			return errors.New("unexpected call")
		}
		return nil
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "fake gh %q: %v\n", args, err)
		return 9
	}
	if answer == nil {
		return 0
	}
	raw, err := json.Marshal(answer)
	if err != nil {
		return 9
	}
	if filter := value("--jq"); filter != "" {
		cmd := exec.Command("jq", "-r", filter)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(raw), os.Stdout, os.Stderr
		if cmd.Run() != nil {
			return 9
		}
		return status
	}
	fmt.Println(string(raw))
	return status
}

func (h *fakeHub) steps(args []string) []any {
	for _, r := range h.Runs {
		if r.Started && strings.Contains(strings.Join(args, " "), strconv.FormatInt(r.ID, 10)) {
			return []any{struct{}{}}
		}
	}
	return []any{}
}

func (h *fakeHub) mark(sha, description, creator string) {
	at := time.Date(2026, 12, 28, 12, 0, len(h.Calls)+len(h.Statuses), 0, time.UTC)
	h.Statuses[sha] = &fakeStatus{State: "success", Description: description, Creator: creator, CreatedAt: at}
	for _, p := range h.PRs {
		if p.Head == sha {
			p.History = append(p.History, description)
		}
	}
}

func (p *fakePR) view() map[string]any {
	return map[string]any{"number": p.Number, "state": p.State, "title": p.Title, "body": p.Body, "isDraft": p.Draft, "isCrossRepository": p.Fork,
		"baseRefName": p.Base, "headRefName": p.Branch, "headRefOid": p.Head, "mergeCommit": map[string]string{"oid": p.Merged}}
}

var alias = regexp.MustCompile(`p(\d+):pullRequest\(`)

func (h *fakeHub) graphql(query string) any {
	node := func(p *fakePR) any {
		if p == nil {
			return nil
		}
		v := p.view()
		var status any
		if s := h.Statuses[p.Head]; s != nil {
			status = map[string]any{"context": map[string]any{"state": strings.ToUpper(s.State), "description": s.Description, "createdAt": s.CreatedAt, "creator": map[string]string{"login": s.Creator}}}
		}
		v["commits"] = map[string]any{"nodes": []any{map[string]any{"commit": map[string]any{"oid": p.Head, "status": status}}}}
		return v
	}
	repo := map[string]any{"owner": map[string]string{"login": fakeOwner}}
	var problems []any
	if strings.Contains(query, "pullRequests(states:OPEN") {
		nodes := []any{}
		for _, p := range h.PRs {
			if p.State == "OPEN" {
				nodes = append(nodes, node(p))
			}
		}
		repo["pullRequests"] = map[string]any{"nodes": nodes, "pageInfo": map[string]any{"hasNextPage": false}}
		repo["defaultBranchRef"] = json.RawMessage(`{"branchProtectionRule":{"requiredStatusCheckContexts":["Lint","Build"]}}`)
	}
	for _, m := range alias.FindAllStringSubmatch(query, -1) {
		n, _ := strconv.Atoi(m[1])
		repo["p"+m[1]] = node(h.PRs[n])
		if h.PRs[n] == nil {
			problems = append(problems, map[string]string{"type": "NOT_FOUND"})
		}
	}
	return map[string]any{"data": map[string]any{"repository": repo}, "errors": problems}
}

func passing() []Check {
	return []Check{{"Lint", "pass", "SUCCESS"}, {"Build", "pass", "SUCCESS"}, {"Long suite", "skipping", "SKIPPED"}}
}

func (h *fakeHub) checks(n int) []Check {
	p := h.PRs[n]
	if !strings.HasPrefix(p.Branch, "batch/") {
		return p.Checks
	}
	if word, rest, ok := strings.Cut(h.AtPoll, " "); ok {
		h.AtPoll = ""
		other, _ := strconv.Atoi(rest)
		switch word {
		case "hold":
			_ = os.WriteFile(os.Getenv("FAKE_SWITCH"), []byte(`{"by":"release","reason":"promote"}`), 0o600)
		case "stranger":
			h.PRs[other] = &fakePR{Number: other, State: "OPEN", Fork: true, Base: "main", Branch: "x", Head: p.Head}
		case "unmark":
			h.mark(h.PRs[other].Head, "not ready: taken back", fakeOwner)
		case "main":
			remoteGit("update-ref", "refs/heads/main", h.PRs[other].Head)
		}
	}
	if h.Pending {
		return []Check{{"Lint", "pending", "IN_PROGRESS"}}
	}
	for _, set := range h.Bad {
		if !slices.ContainsFunc(set, func(n int) bool { return !contains(p.Head, h.PRs[n].Head) }) {
			bucket := "fail"
			if h.FailWith == "CANCELLED" {
				bucket = "cancel"
			}
			return []Check{{"Lint", bucket, h.FailWith}, {"Build", "pending", "QUEUED"}}
		}
	}
	return passing()
}

func (h *fakeHub) merge(batch *fakePR, head string) error {
	if batch.Head != head {
		return errors.New("the head moved")
	}
	main := remoteGit("rev-parse", "refs/heads/main")
	batch.Merged = remoteGit("commit-tree", head+"^{tree}", "-p", main, "-p", head, "-m", fmt.Sprintf("Merge pull request #%d", batch.Number))
	remoteGit("update-ref", "refs/heads/main", batch.Merged)
	remoteGit("update-ref", "-d", "refs/heads/"+batch.Branch)
	for _, p := range h.PRs {
		if p.State == "OPEN" && contains(batch.Merged, p.Head) {
			p.State, p.Merged = "MERGED", batch.Merged
		}
	}
	return nil
}

func contains(tip, commit string) bool {
	return exec.Command("git", "-C", os.Getenv("FAKE_REMOTE"), "merge-base", "--is-ancestor", commit, tip).Run() == nil
}

func remoteGit(args ...string) string {
	out, err := exec.Command("git", append([]string{"-C", os.Getenv("FAKE_REMOTE")}, args...)...).Output()
	if err != nil {
		panic(fmt.Sprintf("git %q: %v", args, err))
	}
	return strings.TrimSpace(string(out))
}

// world is one test's repository, GitHub and queue.
type world struct {
	*testing.T
	q       *Queue
	work    string
	start   string
	out     *bytes.Buffer
	notices []string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{T: t, work: filepath.Join(dir, "work"), out: &bytes.Buffer{}}
	bin := filepath.Join(dir, "bin")
	for _, d := range []string{bin, filepath.Join(dir, "home"), filepath.Join(w.work, "scripts"), filepath.Join(w.work, migrationsPath)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tools := []string{"gh", "sleep"}
	if runtime.GOOS != "darwin" {
		tools = append(tools, "lockf")
	}
	for _, name := range tools {
		if err := os.Symlink(self, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range map[string]string{
		"PATH": bin + ":" + os.Getenv("PATH"), "HOME": filepath.Join(dir, "home"), "FAKE_DIR": dir, "FAKE_REMOTE": filepath.Join(dir, "origin.git"),
		"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_SYSTEM": "/dev/null",
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com",
	} {
		t.Setenv(name, value)
	}
	script, err := os.ReadFile(filepath.Join("..", "..", "..", "scripts", "merge-batch.sh"))
	if err != nil {
		t.Fatal(err)
	}
	w.write("scripts/merge-batch.sh", string(script))
	w.write("shared.txt", "one\n")
	w.write(migrationsPath+"/20260101000000_first.up.sql", "")
	w.run("init", "-q", "--bare", "-b", "main", os.Getenv("FAKE_REMOTE"))
	w.run("init", "-q", "-b", "main")
	w.run("add", "-A")
	w.run("commit", "-q", "-m", "base")
	w.run("remote", "add", "origin", os.Getenv("FAKE_REMOTE"))
	w.run("push", "-q", "origin", "main")
	w.start = w.run("rev-parse", "main")
	raw, err := json.Marshal(fakeHub{PRs: map[int]*fakePR{}, Statuses: map[string]*fakeStatus{}, Next: 9000, FailWith: "FAILURE"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hubPath(), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if w.q, err = New(w.work, w.out); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_SWITCH", w.q.hold.path)
	w.q.holdEvery, w.q.marksEvery = 10*time.Millisecond, 50*time.Millisecond
	w.q.now = func() time.Time { return time.Date(2026, 12, 28, 12, 30, 0, 0, time.UTC) }
	w.q.notify = func(text string) error {
		w.notices = append(w.notices, text)
		return nil
	}
	w.mainRuns(fakeRun{ID: 100, Status: "completed", Conclusion: "success", Commit: w.start})
	return w
}

func (w *world) write(name, content string) {
	w.Helper()
	path := filepath.Join(w.work, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		w.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		w.Fatal(err)
	}
}

func (w *world) run(args ...string) string {
	w.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = w.work
	out, err := cmd.CombinedOutput()
	if err != nil {
		w.Fatalf("git %q: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (w *world) hub(change func(h *fakeHub)) {
	w.Helper()
	if err := withHub(func(h *fakeHub) error { change(h); return nil }); err != nil {
		w.Fatal(err)
	}
}

func (w *world) mainRuns(runs ...fakeRun) {
	w.hub(func(h *fakeHub) { h.Runs = append([]fakeRun{}, runs...) })
}

func branch(n int) string { return fmt.Sprintf("PSY-%d/change", n) }

// pull opens a pull request, or pushes to it when it exists, with a commit
// that writes file on top of the named ones, or of the first main.
func (w *world) pull(n int, file string, on ...int) {
	w.Helper()
	from := w.start
	if len(on) > 0 {
		from = branch(on[0])
	}
	w.run("checkout", "-q", "-B", branch(n), from)
	for _, other := range on[min(1, len(on)):] {
		w.run("merge", "-q", "--no-edit", branch(other))
	}
	w.write(file, fmt.Sprintf("change %d\n", n))
	w.run("add", "-A")
	w.run("commit", "-q", "-m", fmt.Sprintf("PSY-%d: change", n))
	w.publish(n)
}

func (w *world) publish(n int) {
	w.Helper()
	head := w.run("rev-parse", branch(n))
	w.run("checkout", "-q", "main")
	w.run("push", "-q", "-f", "origin", branch(n)+":refs/heads/"+branch(n), fmt.Sprintf("%s:refs/pull/%d/head", branch(n), n))
	w.hub(func(h *fakeHub) {
		if h.PRs[n] == nil {
			h.PRs[n] = &fakePR{Number: n, State: "OPEN", Title: fmt.Sprintf("PSY-%d: change", n), Body: "## Summary\r\n## Adversarial review\r\nCLEAN", Base: "main", Branch: branch(n), Checks: passing()}
		}
		h.PRs[n].Head = head
	})
}

// simple opens independent pull requests and marks them.
func (w *world) simple(prs ...int) {
	w.Helper()
	for _, n := range prs {
		w.pull(n, fmt.Sprintf("f%d.txt", n))
		w.mark(n, Mark{})
	}
}

func (w *world) mark(n int, m Mark) {
	w.Helper()
	if err := w.q.Ready(w.Context(), n, m, w.pr(n).Head, false); err != nil {
		w.Fatal(err)
	}
}

func (w *world) edit(n int, change func(p *fakePR)) { w.hub(func(h *fakeHub) { change(h.PRs[n]) }) }

func (w *world) pr(n int) (p fakePR) {
	w.hub(func(h *fakeHub) { p = *h.PRs[n] })
	return p
}

func (w *world) status() string {
	w.Helper()
	w.out.Reset()
	if err := w.q.Status(w.Context()); err != nil {
		w.Fatal(err)
	}
	return w.out.String()
}

// script runs merge-batch.sh as a person would.
func (w *world) script(args ...string) (string, error) {
	cmd := exec.Command("bash", append([]string{"scripts/merge-batch.sh"}, args...)...)
	cmd.Dir = w.work
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// version commits to main from a second clone, so the main checkout stays
// behind.
func (w *world) version(text string) {
	w.Helper()
	other := filepath.Join(os.Getenv("FAKE_DIR"), "other")
	git := func(args ...string) {
		w.Helper()
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			w.Fatalf("git %q: %v: %s", args, err, out)
		}
	}
	if _, err := os.Stat(other); err != nil {
		git("clone", "-q", os.Getenv("FAKE_REMOTE"), other)
	}
	if err := os.WriteFile(filepath.Join(other, "backend", "version"), []byte(text), 0o600); err != nil {
		w.Fatal(err)
	}
	git("-C", other, "add", "-A")
	git("-C", other, "commit", "-q", "-m", text)
	git("-C", other, "push", "-q", "origin", "main")
}
