package testutil

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
)

// lifelineChildEnv holds the file the re-executed test binary writes its
// container's ID to.
const lifelineChildEnv = "TESTUTIL_LIFELINE_CHILD_OUT"

// Databases handed out at the same time share one server and one migrated
// schema, and none sees another's rows.
func TestSetupTestPostgres_ConcurrentCallersGetPrivateDatabases(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	const callers = 6
	containers := make([]string, callers)
	names := make([]string, callers)

	t.Run("callers", func(t *testing.T) {
		for i := range callers {
			t.Run(fmt.Sprint(i), func(t *testing.T) {
				t.Parallel()
				td := SetupTestPostgres(t)
				defer td.Cleanup()

				containers[i] = td.Container.GetContainerID()
				require.NoError(t, td.DB.Raw("SELECT current_database()").Scan(&names[i]).Error)
				require.NoError(t, td.DB.Exec("INSERT INTO artists (name) VALUES ('the only row')").Error)
				var artists int64
				require.NoError(t, td.DB.Raw("SELECT count(*) FROM artists WHERE name = 'the only row'").Scan(&artists).Error)
				require.EqualValues(t, 1, artists)
			})
		}
	})

	seen := map[string]bool{}
	for i := range callers {
		require.Equal(t, containers[0], containers[i], "every caller shares one server")
		require.False(t, seen[names[i]], "%s was handed out twice", names[i])
		seen[names[i]] = true
	}
}

// Cleanup drops the database although a session outside the pool and a
// transaction inside it are still open, and leaves the server usable.
func TestCleanup_DropsADatabaseWithLeakedConnections(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	td := SetupTestPostgres(t)
	server, err := sharedTestServer()
	require.NoError(t, err)
	var name string
	require.NoError(t, td.DB.Raw("SELECT current_database()").Scan(&name).Error)

	sqlDB, err := td.DB.DB()
	require.NoError(t, err)
	tx, err := sqlDB.Begin()
	require.NoError(t, err)
	_, err = tx.Exec("LOCK TABLE artists")
	require.NoError(t, err)
	leaked, err := server.connect(context.Background(), name)
	require.NoError(t, err)

	require.NoError(t, td.drop())
	require.Error(t, leaked.Ping(context.Background()), "the leaked session was ended")

	next := SetupTestPostgres(t)
	defer next.Cleanup()
	var stillThere int64
	require.NoError(t, next.DB.Raw("SELECT count(*) FROM pg_database WHERE datname = ?", name).Scan(&stillThere).Error)
	require.Zero(t, stillThere)
}

// A migration that fails is named in the error, and the server it failed on
// is removed.
func TestStartTestServer_FailedMigrationIsReportedAndLeavesNoContainer(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "000001_broken.up.sql"), []byte("SELECT no_such_column"), 0o600))
	before := containersOf(t, os.Getpid())

	_, err := startTestServer(dir)

	require.ErrorContains(t, err, "000001_broken.up.sql")
	require.ErrorContains(t, err, "no_such_column")
	require.ElementsMatch(t, before, containersOf(t, os.Getpid()), "a container outlived its failed setup")
}

// The server stops when the process that started it is killed, with the
// testcontainers reaper switched off so only the lifeline can have done it.
func TestLifeline_ServerStopsWithAKilledProcess(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	out := filepath.Join(t.TempDir(), "container-id")
	var output strings.Builder
	child := exec.Command(os.Args[0], "-test.run=^TestLifelineChild$", "-test.v")
	child.Env = append(os.Environ(), lifelineChildEnv+"="+out, "TESTCONTAINERS_RYUK_DISABLED=true")
	child.Stdout, child.Stderr = &output, &output
	docker := dockerClient(t)
	require.NoError(t, child.Start())
	exited := make(chan error, 1)
	go func() { exited <- child.Wait(); close(exited) }()
	// With the reaper off, nothing else removes what the child started.
	t.Cleanup(func() {
		_ = child.Process.Kill()
		<-exited
		for _, id := range containersOf(t, child.Process.Pid) {
			_, err := docker.ContainerRemove(context.Background(), id, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
			assert.NoError(t, err)
		}
	})

	var id string
	require.Eventually(t, func() bool {
		written, err := os.ReadFile(out)
		id = string(written)
		return err == nil && id != "" || len(exited) > 0
	}, 3*time.Minute, 100*time.Millisecond, "the child never started its server")
	if id == "" {
		t.Fatalf("the child exited without a server: %v\n%s", <-exited, output.String())
	}
	running := func() bool {
		inspected, err := docker.ContainerInspect(context.Background(), id, client.ContainerInspectOptions{})
		return err != nil || inspected.Container.State.Running
	}
	require.True(t, running(), "the server runs while its process does")

	require.NoError(t, child.Process.Kill())
	<-exited
	require.Eventually(t, func() bool { return !running() }, 30*time.Second, 200*time.Millisecond,
		"the server outlived its process")
}

// TestLifelineChild is the process TestLifeline_ServerStopsWithAKilledProcess
// kills. It does nothing in an ordinary run.
func TestLifelineChild(t *testing.T) {
	out := os.Getenv(lifelineChildEnv)
	if out == "" {
		t.Skip("runs only as another test's child process")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "000001_probe.up.sql"), []byte("SELECT 1"), 0o600))
	server, err := startTestServer(dir)
	require.NoError(t, err)
	// Renamed into place so the parent never reads a partial ID.
	require.NoError(t, os.WriteFile(out+".tmp", []byte(server.container.GetContainerID()), 0o600))
	require.NoError(t, os.Rename(out+".tmp", out))
	time.Sleep(5 * time.Minute)
	runtime.KeepAlive(server)
}

func dockerClient(t *testing.T) *testcontainers.DockerClient {
	t.Helper()
	docker, err := testcontainers.NewDockerClientWithOpts(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() { _ = docker.Close() })
	return docker
}

// containersOf lists the containers a process started, running or not.
func containersOf(t *testing.T, pid int) []string {
	t.Helper()
	list, err := dockerClient(t).ContainerList(context.Background(), client.ContainerListOptions{
		All:     true,
		Filters: client.Filters{}.Add("label", processLabel+"="+strconv.Itoa(pid)),
	})
	require.NoError(t, err)
	ids := make([]string, 0, len(list.Items))
	for _, c := range list.Items {
		ids = append(ids, c.ID)
	}
	return ids
}
