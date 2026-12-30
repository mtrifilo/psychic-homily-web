package mergequeue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

// callLimit bounds one call to GitHub, so that a dead connection ends the run.
const callLimit = time.Minute

// PR is what GitHub says about a pull request.
type PR struct {
	Number              int
	State               string
	Title, Branch, Base string
	Head                string
	Draft, Fork         bool
	// Body is empty unless the pull request was read by Pulls.
	Body string
	// Mark is nil unless the repository's owner marked this very head ready.
	Mark     *Mark
	MarkedAt time.Time
	// TakenBack is the reason on a mark that was taken back.
	TakenBack string
}

func (p PR) member() Member { return Member{PR: p.Number, Head: p.Head, MarkedAt: p.MarkedAt} }

// Member is one mark: a later push or a new mark makes another member.
type Member struct {
	PR       int       `json:"pr"`
	Head     string    `json:"head"`
	MarkedAt time.Time `json:"marked_at"`
}

func (m Member) key() string {
	return fmt.Sprintf("%d@%s@%d", m.PR, m.Head, m.MarkedAt.Unix())
}

// Snapshot is the open pull requests at one moment.
type Snapshot struct {
	// Owner is the login of the repository's owner, the only one whose marks
	// count.
	Owner string
	// Required are the names of the checks that main requires.
	Required []string
	Open     []PR
}

func (s Snapshot) ready() []PR {
	return slices.DeleteFunc(slices.Clone(s.Open), func(p PR) bool { return p.Mark == nil })
}

// GitHub calls gh in a checkout, from which gh knows the repository.
type GitHub struct{ dir string }

func (g GitHub) gh(ctx context.Context, stdin string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, callLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Dir = g.dir
	cmd.Stdin = strings.NewReader(stdin)
	cmd.WaitDelay = time.Second
	var out, problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problem
	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("gh %s: %w: %s", strings.Join(args[:2], " "), err, cut(clean(problem.String()), 300))
	}
	return out.Bytes(), nil
}

const prFields = `number state title isDraft isCrossRepository baseRefName headRefName headRefOid
 commits(last:1){nodes{commit{oid status{context(name:"` + MarkContext + `"){state description createdAt creator{login}}}}}}`

type prNode struct {
	Number            int
	State             string
	Title             string
	Body              string
	IsDraft           bool
	IsCrossRepository bool
	BaseRefName       string
	HeadRefName       string
	HeadRefOid        string
	Commits           struct {
		Nodes []struct {
			Commit struct {
				Oid    string
				Status *struct {
					Context *struct {
						State       string
						Description string
						CreatedAt   time.Time
						Creator     *struct{ Login string }
					}
				}
			}
		}
	}
}

func (n prNode) pr(owner string) PR {
	p := PR{Number: n.Number, State: n.State, Title: n.Title, Body: n.Body, Branch: n.HeadRefName,
		Base: n.BaseRefName, Head: n.HeadRefOid, Draft: n.IsDraft, Fork: n.IsCrossRepository}
	// Anyone can open a pull request from a fork on a commit that has a mark.
	if n.IsCrossRepository || len(n.Commits.Nodes) != 1 {
		return p
	}
	commit := n.Commits.Nodes[0].Commit
	if commit.Oid != n.HeadRefOid || commit.Status == nil || commit.Status.Context == nil {
		return p
	}
	status := commit.Status.Context
	// A workflow's token sets statuses as github-actions[bot].
	if status.Creator == nil || owner == "" || status.Creator.Login != owner {
		return p
	}
	if reason, ok := strings.CutPrefix(status.Description, notReadyPrefix); ok {
		p.TakenBack = reason
	}
	if mark, ok := ParseMark(status.Description); ok && status.State == "SUCCESS" {
		p.Mark, p.MarkedAt = &mark, status.CreatedAt
	}
	return p
}

// graphql sends a query about this repository. gh fills in {owner} and {repo}.
// A pull request that does not exist is null in the answer, not an error.
func (g GitHub) graphql(ctx context.Context, answer any, query string, fields ...string) error {
	args := append([]string{"api", "graphql", "-F", "owner={owner}", "-F", "name={repo}", "-f", "query=" + query}, fields...)
	out, callErr := g.gh(ctx, "", args...)
	reply := struct {
		Data   json.RawMessage
		Errors []struct{ Type string }
	}{}
	if err := json.Unmarshal(out, &reply); err != nil {
		return errors.Join(callErr, fmt.Errorf("GitHub's answer is not what was expected: %w", err))
	}
	for _, e := range reply.Errors {
		if e.Type != "NOT_FOUND" {
			return errors.Join(callErr, errors.New("GitHub answered with an error"))
		}
	}
	if callErr != nil && len(reply.Errors) == 0 {
		return callErr
	}
	return json.Unmarshal(reply.Data, answer)
}

// Snapshot reads every open pull request, with one call for each hundred.
func (g GitHub) Snapshot(ctx context.Context) (Snapshot, error) {
	const query = `query($owner:String!,$name:String!,$after:String){repository(owner:$owner,name:$name){
 owner{login} defaultBranchRef{branchProtectionRule{requiredStatusCheckContexts}}
 pullRequests(states:OPEN,first:100,after:$after){pageInfo{hasNextPage endCursor} nodes{` + prFields + `}}}}`
	var s Snapshot
	var fields []string
	for {
		var answer struct {
			Repository struct {
				Owner            struct{ Login string }
				DefaultBranchRef struct {
					BranchProtectionRule *struct{ RequiredStatusCheckContexts []string }
				}
				PullRequests struct {
					PageInfo struct {
						HasNextPage bool
						EndCursor   string
					}
					Nodes []prNode
				}
			}
		}
		if err := g.graphql(ctx, &answer, query, fields...); err != nil {
			return Snapshot{}, err
		}
		repo := answer.Repository
		if rule := repo.DefaultBranchRef.BranchProtectionRule; rule != nil {
			s.Required = rule.RequiredStatusCheckContexts
		}
		if len(s.Required) == 0 || repo.Owner.Login == "" {
			return Snapshot{}, errors.New("GitHub names no required checks for main, or no owner")
		}
		s.Owner = repo.Owner.Login
		for _, node := range repo.PullRequests.Nodes {
			s.Open = append(s.Open, node.pr(s.Owner))
		}
		if !repo.PullRequests.PageInfo.HasNextPage {
			return s, nil
		}
		fields = []string{"-f", "after=" + repo.PullRequests.PageInfo.EndCursor}
	}
}

// Pulls reads the named pull requests in any state, with their bodies, in one
// call. One that does not exist is missing from the answer.
func (g GitHub) Pulls(ctx context.Context, wanted []int) (map[int]PR, error) {
	found := map[int]PR{}
	if len(wanted) == 0 {
		return found, nil
	}
	query := `query($owner:String!,$name:String!){repository(owner:$owner,name:$name){owner{login}`
	for _, n := range wanted {
		query += fmt.Sprintf(" p%d:pullRequest(number:%d){%s body}", n, n, prFields)
	}
	var answer struct{ Repository map[string]json.RawMessage }
	if err := g.graphql(ctx, &answer, query+"}}"); err != nil {
		return nil, err
	}
	var owner struct{ Login string }
	if err := json.Unmarshal(answer.Repository["owner"], &owner); err != nil {
		return nil, fmt.Errorf("GitHub did not name the repository's owner: %w", err)
	}
	for _, n := range wanted {
		var node *prNode
		if err := json.Unmarshal(answer.Repository[fmt.Sprintf("p%d", n)], &node); err != nil {
			return nil, fmt.Errorf("read #%d: %w", n, err)
		}
		if node != nil {
			found[n] = node.pr(owner.Login)
		}
	}
	return found, nil
}

// Check is one check of a pull request as gh sums it up. Bucket is pass, fail,
// pending, skipping or cancel; State is GitHub's own word.
type Check struct {
	Name   string `json:"name"`
	Bucket string `json:"bucket"`
	State  string `json:"state"`
}

// Checks reads the checks of a pull request, the newest run of each. gh ends
// with an error for a pending or failed check, so its rows are what counts.
func (g GitHub) Checks(ctx context.Context, pr int) ([]Check, error) {
	out, callErr := g.gh(ctx, "", "pr", "checks", fmt.Sprint(pr), "--json", "name,bucket,state")
	var checks []Check
	if err := json.Unmarshal(out, &checks); err != nil {
		if callErr != nil && strings.Contains(callErr.Error(), "no checks reported") {
			return nil, nil
		}
		return nil, errors.Join(callErr, err)
	}
	return checks, nil
}

// checkProblems sorts out what keeps checks from allowing a merge, by the rule
// of merge-batch.sh: every required check passed, and no other one failed or
// still runs.
func checkProblems(checks []Check, required []string) (failed, missing []string) {
	for _, c := range checks {
		switch c.Bucket {
		case "fail", "cancel":
			failed = append(failed, clean(c.Name))
		case "pending":
			missing = append(missing, clean(c.Name))
		}
	}
	for _, name := range required {
		if !slices.ContainsFunc(checks, func(c Check) bool { return c.Name == name && (c.Bucket == "pass" || c.Bucket == "pending") }) {
			missing = append(missing, clean(name))
		}
	}
	return failed, missing
}

var (
	reviewSection = regexp.MustCompile(`(?im)^## adversarial review`)
	skipsChecks   = regexp.MustCompile(`(?i)\[(skip ci|ci skip|no ci|skip actions|actions skip)\]`)
)

// lastingProblem is why merge-batch.sh would leave the pull request out until
// someone changes it, or empty.
func lastingProblem(p PR) string {
	switch {
	case p.State != "OPEN":
		return "it is " + strings.ToLower(clean(p.State))
	case p.Draft:
		return "it is a draft"
	case p.Fork:
		return "it comes from a fork"
	case p.Base != "main":
		return "its base is " + clean(p.Base) + ", not main"
	case !reviewSection.MatchString(p.Body):
		return `it has no "## Adversarial review" section`
	case skipsChecks.MatchString(p.Title):
		return "its title has a marker that skips CI"
	}
	return ""
}

// SetMark puts a description on a commit and returns who GitHub says did it.
func (g GitHub) SetMark(ctx context.Context, sha, description string) (string, error) {
	out, err := g.gh(ctx, "", "api", "repos/{owner}/{repo}/statuses/"+sha,
		"-f", "state=success", "-f", "context="+MarkContext, "-f", "description="+description)
	if err != nil {
		return "", err
	}
	var status struct{ Creator struct{ Login string } }
	err = json.Unmarshal(out, &status)
	return status.Creator.Login, err
}

// Comment writes on a pull request.
func (g GitHub) Comment(ctx context.Context, pr int, body string) error {
	_, err := g.gh(ctx, body, "pr", "comment", fmt.Sprint(pr), "--body-file", "-")
	return err
}

// Verdict is the state of main: green, red or untested.
type Verdict struct {
	State string
	// Commit is the one whose run decided, empty when none did.
	Commit string
	Text   string
}

// Main reads main's verdict by the rule of merge-batch.sh, which has the last
// word: the newest finished CI run of a push decides. A cancelled run in which
// no job ran a step was replaced by a newer push and is no verdict; one that
// did start was stopped by a time limit or a person, and is red. One that is
// being run again has lost its verdict and is waited for.
func (g GitHub) Main(ctx context.Context) (Verdict, error) {
	out, err := g.gh(ctx, "", "api", "repos/{owner}/{repo}/actions/workflows/ci.yml/runs?branch=main&event=push&per_page=30")
	if err != nil {
		return Verdict{}, err
	}
	var answer struct {
		Runs []struct {
			ID         int64  `json:"id"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
			Commit     string `json:"head_sha"`
			Attempt    int    `json:"run_attempt"`
		} `json:"workflow_runs"`
	}
	if err := json.Unmarshal(out, &answer); err != nil {
		return Verdict{}, fmt.Errorf("read main's CI runs: %w", err)
	}
	// A red run can be older than the commit that fixes it.
	newer := ""
	red := func(commit, text string) (Verdict, error) {
		return Verdict{State: "red", Commit: commit, Text: fmt.Sprintf("red: %s, on commit %.9s%s", text, clean(commit), newer)}, nil
	}
	for i, run := range answer.Runs {
		switch {
		case run.Status != "completed" && run.Attempt > 1:
			return Verdict{State: "untested", Text: fmt.Sprintf("untested: CI run %d is being run again", run.ID)}, nil
		case run.Status != "completed":
			newer = "; a newer commit is still being tested"
		case run.Conclusion == "success":
			return Verdict{State: "green", Commit: run.Commit, Text: "green"}, nil
		case run.Conclusion != "cancelled":
			return red(run.Commit, fmt.Sprintf("CI run %d ended as %s", run.ID, clean(run.Conclusion)))
		default:
			started, err := g.started(ctx, run.ID)
			if err != nil {
				return Verdict{}, err
			}
			if started {
				return red(run.Commit, fmt.Sprintf("CI run %d was cancelled after it had started", run.ID))
			}
			if i == 0 {
				return Verdict{State: "untested",
					Text: fmt.Sprintf("untested: its newest CI run, %d, was cancelled before it started", run.ID)}, nil
			}
		}
	}
	return Verdict{State: "untested", Text: "untested: no CI run with a verdict"}, nil
}

func (g GitHub) started(ctx context.Context, run int64) (bool, error) {
	out, err := g.gh(ctx, "", "api", fmt.Sprintf("repos/{owner}/{repo}/actions/runs/%d/jobs?per_page=100", run))
	if err != nil {
		return false, err
	}
	var answer struct {
		Jobs []struct{ Steps []struct{} }
	}
	if err := json.Unmarshal(out, &answer); err != nil {
		return false, fmt.Errorf("read the jobs of CI run %d: %w", run, err)
	}
	for _, job := range answer.Jobs {
		if len(job.Steps) > 0 {
			return true, nil
		}
	}
	return false, nil
}
