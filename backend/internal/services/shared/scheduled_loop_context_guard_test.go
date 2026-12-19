package shared

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Shutdown cancels a scheduled loop through the context RunScheduledLoop hands
// each cycle. A cycle that discards that context cannot be cancelled: shutdown
// either waits for it under its stop deadline or leaves it running until the
// process exits.
//
// This test parses every non-test .go file under backend/ for RunScheduledLoop
// calls whose work function discards its context, and fails when the set
// differs from the allowlist below. The work function is a func literal, or a
// function or a method on the enclosing method's receiver declared in the same
// package; any other form fails the test as one it cannot check. A work
// function discards its context when its parameter is unnamed, is `_`, or is
// never mentioned in its body.
//
// What it does NOT do: follow the context past the work function. A work
// function that passes its context on to a callee that ignores it, or that
// calls context.Background() itself, passes this test. A work function that
// mentions its context's name anywhere counts as using it (a field or a new
// variable spelled the same counts too), even when some of its calls run
// without it. Sites are counted per enclosing function, so a second
// discarding call in a function already listed adds no entry.
//
// If you add a site, say what a kill mid-cycle costs. Better: pass the context
// through and remove the entry.
var contextDiscardingLoopAllowlist = map[string]string{
	"internal/services/admin/auto_promotion.go:AutoPromotionService.run":                          "a kill between a user's tier update and its email loses that email",
	"internal/services/catalog/radio_fetch_service.go:RadioFetchService.runFetchLoop":             "station syncs run on context.Background(); a kill leaves the sync run row 'running'",
	"internal/services/catalog/radio_fetch_service.go:RadioFetchService.runBackfillLoop":          "stopCh is checked between shows; a kill leaves the sync run row 'running'",
	"internal/services/catalog/radio_fetch_service.go:RadioFetchService.runJanitorLoop":           "stopCh is checked only inside the backfill step; a kill leaves reconciles part-applied",
	"internal/services/catalog/radio_fetch_service.go:RadioFetchService.runScheduleLoop":          "one WFMU scrape and apply; a kill can leave the schedule part-applied",
	"internal/services/catalog/radio_fetch_service.go:RadioFetchService.runSlotFetchLoop":         "scoped syncs run on context.Background(); a kill leaves sync run rows 'running'",
	"internal/services/catalog/radio_fetch_service.go:RadioFetchService.runSubstreamScheduleLoop": "three WFMU scrapes and applies; a kill can leave a schedule part-applied",
	"internal/services/catalog/radio_fetch_service.go:RadioFetchService.runDiscoverLoop":          "stopCh is checked between stations; a kill can lose a new show's Discord notice",
	"internal/services/engagement/collection_digest.go:CollectionDigestService.run":               "each send comes before its mark; a kill between them sends that digest again",
	"internal/services/engagement/reminder.go:ReminderService.run":                                "each send comes before its mark; a kill between them sends that reminder again",
	"internal/services/engagement/scene_digest.go:SceneDigestService.run":                         "each send comes before its mark; a kill between them sends that digest again",
}

func TestScheduledLoopCallbacksUseTheirContext(t *testing.T) {
	backendRoot, err := filepath.Abs("../../..")
	require.NoError(t, err)

	packages, err := parseGoPackages(backendRoot)
	require.NoError(t, err)

	sites := findContextDiscardingLoops(packages)
	if sites.calls == 0 {
		t.Fatalf("no RunScheduledLoop calls found under %s; the walk root is wrong", backendRoot)
	}
	for _, site := range sites.unchecked {
		t.Errorf("%s passes RunScheduledLoop a work function this test cannot resolve.\n"+
			"Pass a func literal, or a function or a method on the receiver declared in the same package.", site)
	}

	var unknown, stale []string
	for site, reason := range contextDiscardingLoopAllowlist {
		if strings.TrimSpace(reason) == "" {
			t.Errorf("contextDiscardingLoopAllowlist lists %s with no reason; say what a kill mid-cycle costs", site)
		}
	}
	for site := range sites.discarding {
		if _, ok := contextDiscardingLoopAllowlist[site]; !ok {
			unknown = append(unknown, site)
		}
	}
	for site := range contextDiscardingLoopAllowlist {
		if !sites.discarding[site] {
			stale = append(stale, site)
		}
	}
	sort.Strings(unknown)
	sort.Strings(stale)
	for _, site := range unknown {
		t.Errorf("%s runs a scheduled loop whose work function discards its context, and is not in\n"+
			"contextDiscardingLoopAllowlist. Shutdown cannot cancel that work. Pass the context through,\n"+
			"or add the site with what a kill mid-cycle costs.", site)
	}
	for _, site := range stale {
		t.Errorf("contextDiscardingLoopAllowlist lists %s, which no longer runs a scheduled loop that\n"+
			"discards its context; remove the entry", site)
	}
}

// The detector itself, on source written to exercise each form it handles.
func TestFindContextDiscardingLoops(t *testing.T) {
	const src = `package demo

import (
	"context"

	"example/shared"
)

type svc struct{}

func (s *svc) blankLiteral(ctx context.Context) {
	shared.RunScheduledLoop(ctx, shared.LoopConfig{}, func(_ context.Context) {})
}

func (s *svc) unnamedLiteral(ctx context.Context) {
	shared.RunScheduledLoop(ctx, shared.LoopConfig{}, func(context.Context) {})
}

func (s *svc) unusedLiteral(ctx context.Context) {
	shared.RunScheduledLoop(ctx, shared.LoopConfig{}, func(cycleCtx context.Context) { s.work() })
}

func (s *svc) usedLiteral(ctx context.Context) {
	shared.RunScheduledLoop(ctx, shared.LoopConfig{}, func(cycleCtx context.Context) { s.cycle(cycleCtx) })
}

func (s *svc) blankMethod(ctx context.Context) {
	shared.RunScheduledLoop(ctx, shared.LoopConfig{}, s.ignores)
}

func (s *svc) usedMethod(ctx context.Context) {
	shared.RunScheduledLoop(ctx, shared.LoopConfig{}, s.cycle)
}

func (s *svc) usedFunc(ctx context.Context) {
	shared.RunScheduledLoop(ctx, shared.LoopConfig{}, cycleFunc)
}

func (s *svc) otherReceiver(ctx context.Context, o *svc) {
	shared.RunScheduledLoop(ctx, shared.LoopConfig{}, o.cycle)
}

func (s *svc) work()                         {}
func (s *svc) ignores(_ context.Context)     {}
func (s *svc) cycle(ctx context.Context)     { _ = ctx }
func cycleFunc(ctx context.Context)          { _ = ctx }
`
	file, err := parser.ParseFile(token.NewFileSet(), "demo.go", src, 0)
	require.NoError(t, err)

	sites := findContextDiscardingLoops(map[string][]sourceFile{
		"demo": {{rel: "demo/demo.go", file: file}},
	})

	assert.Equal(t, 8, sites.calls)
	assert.Equal(t, map[string]bool{
		"demo/demo.go:svc.blankLiteral":   true,
		"demo/demo.go:svc.unnamedLiteral": true,
		"demo/demo.go:svc.unusedLiteral":  true,
		"demo/demo.go:svc.blankMethod":    true,
	}, sites.discarding)
	assert.Equal(t, []string{"demo/demo.go:svc.otherReceiver"}, sites.unchecked)
}

// sourceFile is one parsed non-test file and its path relative to backend/.
type sourceFile struct {
	rel  string
	file *ast.File
}

// parseGoPackages parses every non-test .go file under root, grouped by
// directory.
func parseGoPackages(root string) (map[string][]sourceFile, error) {
	packages := map[string][]sourceFile{}
	fset := token.NewFileSet()
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if name := info.Name(); name == "vendor" || name == "node_modules" || name == ".git" || name == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		dir := filepath.Dir(path)
		packages[dir] = append(packages[dir], sourceFile{rel: filepath.ToSlash(rel), file: file})
		return nil
	})
	return packages, err
}

// loopSites is what findContextDiscardingLoops found.
type loopSites struct {
	// calls counts every RunScheduledLoop call seen.
	calls int
	// discarding holds the sites, as path:Enclosing, whose work function
	// discards its context.
	discarding map[string]bool
	// unchecked holds the sites whose work function could not be resolved.
	unchecked []string
}

// findContextDiscardingLoops finds the RunScheduledLoop calls whose work
// function discards its context. packages maps a directory to its files.
func findContextDiscardingLoops(packages map[string][]sourceFile) loopSites {
	sites := loopSites{discarding: map[string]bool{}}
	for _, files := range packages {
		decls := map[string]*ast.FuncDecl{}
		for _, f := range files {
			for _, decl := range f.file.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok {
					decls[funcDeclKey(fn)] = fn
				}
			}
		}
		for _, f := range files {
			for _, decl := range f.file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok {
					continue
				}
				site := f.rel + ":" + funcDeclKey(fn)
				ast.Inspect(fn, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok || !isRunScheduledLoop(call.Fun) || len(call.Args) != 3 {
						return true
					}
					sites.calls++
					params, body, ok := resolveWork(call.Args[2], fn, decls)
					if !ok {
						sites.unchecked = append(sites.unchecked, site)
						return true
					}
					if discardsFirstParam(params, body) {
						sites.discarding[site] = true
					}
					return true
				})
			}
		}
	}
	sort.Strings(sites.unchecked)
	return sites
}

// isRunScheduledLoop reports whether fun names RunScheduledLoop, qualified or
// not.
func isRunScheduledLoop(fun ast.Expr) bool {
	switch f := fun.(type) {
	case *ast.Ident:
		return f.Name == "RunScheduledLoop"
	case *ast.SelectorExpr:
		return f.Sel.Name == "RunScheduledLoop"
	}
	return false
}

// resolveWork returns the parameters and body of the work function passed to
// RunScheduledLoop from enclosing, or false when it cannot be resolved.
func resolveWork(work ast.Expr, enclosing *ast.FuncDecl, decls map[string]*ast.FuncDecl) (*ast.FieldList, *ast.BlockStmt, bool) {
	switch w := work.(type) {
	case *ast.FuncLit:
		return w.Type.Params, w.Body, true
	case *ast.Ident:
		if fn, ok := decls[w.Name]; ok {
			return fn.Type.Params, fn.Body, true
		}
	case *ast.SelectorExpr:
		recv, ok := w.X.(*ast.Ident)
		if !ok || enclosing.Recv == nil || len(enclosing.Recv.List) == 0 {
			return nil, nil, false
		}
		field := enclosing.Recv.List[0]
		if len(field.Names) == 0 || field.Names[0].Name != recv.Name {
			return nil, nil, false
		}
		if fn, ok := decls[receiverTypeName(field.Type)+"."+w.Sel.Name]; ok {
			return fn.Type.Params, fn.Body, true
		}
	}
	return nil, nil, false
}

// discardsFirstParam reports whether the first parameter is unnamed, `_`, or
// never mentioned in body.
func discardsFirstParam(params *ast.FieldList, body *ast.BlockStmt) bool {
	if params == nil || len(params.List) == 0 {
		return true
	}
	field := params.List[0]
	if len(field.Names) == 0 || field.Names[0].Name == "_" {
		return true
	}
	if body == nil {
		return true
	}
	name := field.Names[0].Name
	used := false
	ast.Inspect(body, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == name {
			used = true
		}
		return !used
	})
	return !used
}

// funcDeclKey renders a declaration as Receiver.Name, or just Name for a plain
// function.
func funcDeclKey(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	return receiverTypeName(fn.Recv.List[0].Type) + "." + fn.Name.Name
}

func receiverTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return receiverTypeName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return receiverTypeName(t.X)
	}
	return "?"
}
