package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/restic/restic/internal/global"
	"github.com/restic/restic/internal/repository"
	"github.com/restic/restic/internal/restic"
	rtest "github.com/restic/restic/internal/test"
)

// testRunInitWithOpts initializes the test repository with the given init
// options and fails the test on error.
func testRunInitWithOpts(t testing.TB, gopts global.Options, opts InitOptions) {
	t.Helper()
	repository.TestUseLowSecurityKDFParameters(t)
	restic.TestDisableCheckPolynomial(t)
	repository.TestSetLockTimeout(t, 0)

	err := withTermStatus(t, gopts, func(ctx context.Context, gopts global.Options) error {
		return runInit(ctx, opts, gopts, nil, gopts.Term)
	})
	rtest.OK(t, err)
}

// openTestRepo opens the test repository for inspection.
func openTestRepo(t testing.TB, gopts global.Options) *repository.Repository {
	t.Helper()
	var repo *repository.Repository
	err := withTermStatus(t, gopts, func(ctx context.Context, gopts global.Options) error {
		var err error
		repo, err = global.OpenRepository(ctx, gopts, restic.NewNoopPrinter())
		return err
	})
	rtest.OK(t, err)
	return repo
}

// writeChunkerTestFile writes a deterministic 3 MiB file to dir.
func writeChunkerTestFile(t *testing.T, dir, name string) {
	t.Helper()
	data := make([]byte, 3*1024*1024)
	var x uint32 = 0x243F6A88
	for i := range data {
		x = x*1664525 + 1013904223
		data[i] = byte(x >> 24)
	}
	rtest.OK(t, os.WriteFile(filepath.Join(dir, name), data, 0o644))
}

func TestInitChunkerSizes(t *testing.T) {
	env, cleanup := withTestEnvironment(t)
	defer cleanup()

	testRunInitWithOpts(t, env.gopts, InitOptions{
		ChunkerMinSize:     64 << 10,
		ChunkerMaxSize:     1 << 20,
		ChunkerAverageBits: 17,
	})

	repo := openTestRepo(t, env.gopts)
	rtest.Equals(t, uint(64<<10), repo.Config().ChunkerMinSize)
	rtest.Equals(t, uint(1<<20), repo.Config().ChunkerMaxSize)
	rtest.Equals(t, 17, repo.Config().ChunkerAverageBits)

	chunkDir := filepath.Join(env.testdata, "chunker")
	rtest.OK(t, os.MkdirAll(chunkDir, 0o755))
	writeChunkerTestFile(t, chunkDir, "chunktest.bin")

	// first backup
	testRunBackup(t, "", []string{chunkDir}, BackupOptions{}, env.gopts)
	testListSnapshots(t, env.gopts, 1)
	stat1 := dirStats(t, env.repo)

	// second backup must not store new data
	testRunBackup(t, "", []string{chunkDir}, BackupOptions{}, env.gopts)
	testListSnapshots(t, env.gopts, 2)
	stat2 := dirStats(t, env.repo)
	rtest.Assert(t, stat2.size <= stat1.size+stat1.size/10,
		"repository grew by %d bytes after the second backup, want less than 10%%", stat2.size-stat1.size)
}

func TestInitChunkerSizesInvalid(t *testing.T) {
	for _, opts := range []InitOptions{
		{ChunkerMinSize: 64 << 10},
		{ChunkerMaxSize: 1 << 20},
		{ChunkerAverageBits: 17},
		{ChunkerMinSize: 32, ChunkerMaxSize: 1 << 20, ChunkerAverageBits: 17},
		{ChunkerMinSize: 1 << 20, ChunkerMaxSize: 64 << 10, ChunkerAverageBits: 17},
		{ChunkerMinSize: 1 << 20, ChunkerMaxSize: 1 << 22, ChunkerAverageBits: 17},
		{ChunkerMinSize: 32 << 10, ChunkerMaxSize: 64 << 10, ChunkerAverageBits: 17},
	} {
		env, cleanup := withTestEnvironment(t)
		err := withTermStatus(t, env.gopts, func(ctx context.Context, gopts global.Options) error {
			return runInit(ctx, opts, gopts, nil, gopts.Term)
		})
		rtest.Assert(t, err != nil, "expected init to fail for %+v", opts)
		cleanup()
	}
}

func TestInitCopyChunkerSizes(t *testing.T) {
	env, cleanup := withTestEnvironment(t)
	defer cleanup()
	env2, cleanup2 := withTestEnvironment(t)
	defer cleanup2()

	// initialize the secondary repository with custom chunker sizes
	testRunInitWithOpts(t, env2.gopts, InitOptions{
		ChunkerMinSize:     64 << 10,
		ChunkerMaxSize:     1 << 20,
		ChunkerAverageBits: 17,
	})

	// copy the chunker parameters to a new repository
	testRunInitWithOpts(t, env.gopts, InitOptions{
		SecondaryRepoOptions: global.SecondaryRepoOptions{
			Repo:     env2.gopts.Repo,
			Password: env2.gopts.Password,
		},
		CopyChunkerParameters: true,
	})

	repo := openTestRepo(t, env.gopts)
	other := openTestRepo(t, env2.gopts)
	rtest.Equals(t, uint(64<<10), repo.Config().ChunkerMinSize)
	rtest.Equals(t, uint(1<<20), repo.Config().ChunkerMaxSize)
	rtest.Equals(t, 17, repo.Config().ChunkerAverageBits)
	rtest.Assert(t, repo.Config().ChunkerPolynomial == other.Config().ChunkerPolynomial,
		"expected equal chunker polynomials, got %v expected %v", repo.Config().ChunkerPolynomial, other.Config().ChunkerPolynomial)
}
