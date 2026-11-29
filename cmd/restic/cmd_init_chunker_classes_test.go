package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/restic/chunker"
	"github.com/restic/restic/internal/global"
	rtest "github.com/restic/restic/internal/test"
)

func TestInitChunkerSizeClassesDefault(t *testing.T) {
	env, cleanup := withTestEnvironment(t)
	defer cleanup()

	testRunInitWithOpts(t, env.gopts, InitOptions{})

	repo := openTestRepo(t, env.gopts)
	rtest.Equals(t, true, repo.Config().ChunkerSizeClasses)
}

func TestInitChunkerSizeClassesDisabled(t *testing.T) {
	env, cleanup := withTestEnvironment(t)
	defer cleanup()

	testRunInitWithOpts(t, env.gopts, InitOptions{NoChunkerSizeClasses: true})

	repo := openTestRepo(t, env.gopts)
	rtest.Equals(t, false, repo.Config().ChunkerSizeClasses)
}

func TestInitCopyChunkerSizeClasses(t *testing.T) {
	// a secondary with the default policy (enabled) is copied as enabled
	env2, cleanup := withTestEnvironment(t)
	defer cleanup()
	testRunInitWithOpts(t, env2.gopts, InitOptions{})

	env, cleanup := withTestEnvironment(t)
	defer cleanup()
	testRunInitWithOpts(t, env.gopts, InitOptions{
		SecondaryRepoOptions: global.SecondaryRepoOptions{
			Repo:     env2.gopts.Repo,
			Password: env2.gopts.Password,
		},
		CopyChunkerParameters: true,
	})
	repo := openTestRepo(t, env.gopts)
	rtest.Equals(t, true, repo.Config().ChunkerSizeClasses)

	// a secondary with the policy disabled is copied as disabled
	env3, cleanup := withTestEnvironment(t)
	defer cleanup()
	testRunInitWithOpts(t, env3.gopts, InitOptions{NoChunkerSizeClasses: true})

	env4, cleanup := withTestEnvironment(t)
	defer cleanup()
	testRunInitWithOpts(t, env4.gopts, InitOptions{
		SecondaryRepoOptions: global.SecondaryRepoOptions{
			Repo:     env3.gopts.Repo,
			Password: env3.gopts.Password,
		},
		CopyChunkerParameters: true,
	})
	repo4 := openTestRepo(t, env4.gopts)
	rtest.Equals(t, false, repo4.Config().ChunkerSizeClasses)
}

func TestInitCopyChunkerSizeClassesConflict(t *testing.T) {
	env2, cleanup := withTestEnvironment(t)
	defer cleanup()
	testRunInitWithOpts(t, env2.gopts, InitOptions{})

	env, cleanup := withTestEnvironment(t)
	defer cleanup()
	err := withTermStatus(t, env.gopts, func(ctx context.Context, gopts global.Options) error {
		return runInit(ctx, InitOptions{
			SecondaryRepoOptions: global.SecondaryRepoOptions{
				Repo:     env2.gopts.Repo,
				Password: env2.gopts.Password,
			},
			CopyChunkerParameters: true,
			NoChunkerSizeClasses:  true,
		}, gopts, nil, gopts.Term)
	})
	rtest.Assert(t, err != nil,
		"expected init to fail when combining --copy-chunker-params with --no-chunker-size-classes")
}

// genDedupData returns a deterministic pseudo-random pattern of the given
// size and seed.
func genDedupData(size int, seed byte) []byte {
	b := make([]byte, size)
	var x = 0x243F6A88 ^ uint32(seed)*0x9e3779b9
	for i := range b {
		x = x*1664525 + 1013904223
		b[i] = byte(x >> 24)
	}
	return b
}

type backupSummaryJSON struct {
	MessageType string `json:"message_type"`
	DataAdded   uint64 `json:"data_added"`
}

// parseBackupSummaryAdded returns the raw bytes added to the repository,
// parsed from the "summary" line of the JSON backup output.
func parseBackupSummaryAdded(t testing.TB, out []byte) uint64 {
	t.Helper()
	var added uint64
	found := false
	for _, line := range bytes.Split(out, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var s backupSummaryJSON
		if err := json.Unmarshal(line, &s); err != nil {
			continue
		}
		if s.MessageType == "summary" {
			added = s.DataAdded
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("could not find the summary line in the backup output:\n%s", out)
	}
	return added
}

// dedupFiles and dedupFileSize are the number and size of the small files
// used by the deduplication scenario (300 KiB files are in the < 1 MiB
// size class).
const (
	dedupFiles    = 6
	dedupFileSize = 300 * 1024
)

// backupDedupScenario writes dedupFiles small files to the environment's
// testdata directory, backs them up, then modifies a volatile header (the
// first 200 bytes of each file) and backs them up again. It returns the
// raw bytes added by the first and the second backup.
func backupDedupScenario(t testing.TB, env *testEnvironment) (uint64, uint64) {
	t.Helper()
	env.gopts.JSON = true

	dir := filepath.Join(env.testdata, "small")
	rtest.OK(t, os.MkdirAll(dir, 0o755))
	write := func(modifyHeader bool) {
		for i := 0; i < dedupFiles; i++ {
			data := genDedupData(dedupFileSize, byte(i))
			if modifyHeader {
				for p := 0; p < 200; p += 7 {
					data[p] ^= 0xff
				}
			}
			rtest.OK(t, os.WriteFile(filepath.Join(dir, "file"+strconv.Itoa(i)), data, 0o644))
		}
	}

	write(false)
	out, err := testRunBackupOutput(t, BackupOptions{}, env.gopts, []string{dir})
	rtest.OK(t, err)
	added1 := parseBackupSummaryAdded(t, out)

	write(true)
	out, err = testRunBackupOutput(t, BackupOptions{}, env.gopts, []string{dir})
	rtest.OK(t, err)
	added2 := parseBackupSummaryAdded(t, out)

	t.Logf("first backup added %d bytes, second added %d bytes", added1, added2)
	return added1, added2
}

// TestBackupChunkerSizeClassesDedup checks the user-visible effect of the
// size-class policy: with the policy enabled, the modified small files
// re-add only their first chunk on the second backup (the remaining chunks
// are identical and deduplicate); without the policy each file is a single
// chunk and the second backup re-adds the whole content.
func TestBackupChunkerSizeClassesDedup(t *testing.T) {
	envOn, cleanup := withTestEnvironment(t)
	defer cleanup()
	testRunInitWithOpts(t, envOn.gopts, InitOptions{})

	envOff, cleanup := withTestEnvironment(t)
	defer cleanup()
	testRunInitWithOpts(t, envOff.gopts, InitOptions{NoChunkerSizeClasses: true})

	added1On, added2On := backupDedupScenario(t, envOn)
	added1Off, added2Off := backupDedupScenario(t, envOff)

	// sanity: the first backup stores the whole content
	rtest.Assert(t, added1On >= dedupFiles*dedupFileSize,
		"the first backup should add at least the raw file data, got %d", added1On)

	// with the policy: the 300 KiB files use the < 1 MiB class (32 KiB
	// min, 512 KiB max, 16 bits). The expected re-added content is the
	// first chunk of each modified file, computed with the repository's
	// own polynomial; the chunks after the first must deduplicate.
	pol := openTestRepo(t, envOn.gopts).Config().ChunkerPolynomial
	var expectedFirst uint64
	for i := 0; i < dedupFiles; i++ {
		data := genDedupData(dedupFileSize, byte(i))
		// same header modification as backupDedupScenario
		for p := 0; p < 200; p += 7 {
			data[p] ^= 0xff
		}
		c := chunker.New(bytes.NewReader(data), pol,
			chunker.WithBoundaries(32*1024, 512*1024), chunker.WithAverageBits(16))
		ch, err := c.Next(nil)
		rtest.OK(t, err)
		expectedFirst += uint64(ch.Length)
	}
	rtest.Assert(t, added2On >= expectedFirst && added2On < expectedFirst+(1<<16),
		"with the size-class policy the second backup should re-add only the first chunks of the modified files (expected ~%d, plus tree blobs), got %d",
		expectedFirst, added2On)

	// without the policy: each 300 KiB file is a single chunk (below the
	// 512 KiB minimum), so the modified files re-add their whole content
	rtest.Assert(t, added2Off > added1Off*95/100,
		"without the size-class policy the second backup should re-add almost the whole content, got %d vs %d", added2Off, added1Off)
}
