package repository

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/restic/chunker"
	"github.com/restic/restic/internal/restic"
	rtest "github.com/restic/restic/internal/test"
)

// genChunkerData returns a deterministic pseudo-random test pattern of the
// given size.
func genChunkerData(size int) []byte {
	data := make([]byte, size)
	var x uint32 = 0x243F6A88
	for i := range data {
		x = x*1664525 + 1013904223
		data[i] = byte(x >> 24)
	}
	return data
}

// testChunkerData returns a deterministic 3 MiB test pattern.
func testChunkerData() []byte {
	return genChunkerData(3 * 1024 * 1024)
}

type chunkerTestReader struct {
	data []byte
	pos  int
}

func (r *chunkerTestReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.pos:])
	r.pos += n
	return n, nil
}

// driveResticChunker feeds data to a restic.Chunker the same way the
// archiver does (Reset with the file size, 512 KiB buffers and stateful
// NextSplitPoint calls) and returns the resulting chunk lengths.
func driveResticChunker(t *testing.T, ch restic.Chunker, data []byte) []int {
	t.Helper()
	ch.Reset(int64(len(data)))
	const bufSize = 512 * 1024
	rd := &chunkerTestReader{data: data}
	buf := make([]byte, bufSize)
	bpos, bmax := 0, 0
	chunk := 0
	var lengths []int
	for {
		if bpos >= bmax {
			n, err := io.ReadFull(rd, buf)
			if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
				t.Fatalf("read: %v", err)
			}
			if n == 0 {
				break
			}
			bpos, bmax = 0, n
		}
		split := ch.NextSplitPoint(buf[bpos:bmax])
		if split == -1 {
			chunk += bmax - bpos
			bpos = bmax
		} else {
			chunk += split
			lengths = append(lengths, chunk)
			chunk = 0
			bpos += split
		}
	}
	if chunk > 0 {
		lengths = append(lengths, chunk)
	}
	return lengths
}

// driveLibraryChunker returns the chunk lengths produced by the chunker
// library for data with the given parameters.
func driveLibraryChunker(t *testing.T, data []byte, pol chunker.Pol, minSize, maxSize uint, avgBits int) []int {
	t.Helper()
	var lengths []int
	c := chunker.New(bytes.NewReader(data), pol, chunker.WithBoundaries(minSize, maxSize), chunker.WithAverageBits(avgBits))
	for {
		ch, err := c.Next(nil)
		if err != nil {
			break
		}
		lengths = append(lengths, int(ch.Length))
	}
	return lengths
}

// TestChunkerDefaultParamsUnchanged checks that repositories without custom
// chunker parameters are chunked exactly as before (library defaults).
func TestChunkerDefaultParamsUnchanged(t *testing.T) {
	repo, _, _ := TestRepositoryWithVersion(t, restic.StableRepoVersion)

	cf := repo.ChunkerFactory()
	rtest.Equals(t, int(chunker.MaxSize), cf.MaxChunkSize())

	data := testChunkerData()
	got := driveResticChunker(t, cf.NewChunker(), data)
	want := driveLibraryChunker(t, data, repo.Config().ChunkerPolynomial, uint(chunker.MinSize), uint(chunker.MaxSize), 20)
	rtest.Equals(t, want, got)
}

// TestChunkerCustomParams checks that a repository initialized with custom
// chunker parameters stores them in the config and chunkers honor them,
// including after Reset.
func TestChunkerCustomParams(t *testing.T) {
	restic.TestDisableCheckPolynomial(t)
	be := TestBackend(t)
	repo, err := New(be, Options{})
	rtest.OK(t, err)

	params := restic.ChunkerParams{MinSize: 64 << 10, MaxSize: 1 << 20, AverageBits: 17}
	pol := testChunkerPol
	rtest.OK(t, repo.Init(context.TODO(), restic.StableRepoVersion, rtest.TestPassword, &pol, params))

	rtest.Equals(t, params.MinSize, repo.Config().ChunkerMinSize)
	rtest.Equals(t, params.MaxSize, repo.Config().ChunkerMaxSize)
	rtest.Equals(t, params.AverageBits, repo.Config().ChunkerAverageBits)

	cf := repo.ChunkerFactory()
	rtest.Equals(t, int(params.MaxSize), cf.MaxChunkSize())

	data := testChunkerData()
	want := driveLibraryChunker(t, data, pol, params.MinSize, params.MaxSize, params.AverageBits)
	got := driveResticChunker(t, cf.NewChunker(), data)
	rtest.Equals(t, want, got)

	// the small chunker must produce more chunks than the default one
	def := driveLibraryChunker(t, data, pol, uint(chunker.MinSize), uint(chunker.MaxSize), 20)
	rtest.Assert(t, len(got) > len(def),
		"expected more chunks with small chunker: got %d, default %d", len(got), len(def))

	// Reset must keep the custom boundaries
	ch := cf.NewChunker()
	rtest.Equals(t, want, driveResticChunker(t, ch, data))
	ch.Reset(int64(len(data)))
	rtest.Equals(t, want, driveResticChunker(t, ch, data))
}

// TestChunkerInitRejectsInvalidParams checks that Init rejects partially
// specified or out-of-range chunker parameters.
func TestChunkerInitRejectsInvalidParams(t *testing.T) {
	restic.TestDisableCheckPolynomial(t)
	pol := testChunkerPol
	for _, bad := range []restic.ChunkerParams{
		{MinSize: 64 << 10},
		{MaxSize: 1 << 20},
		{AverageBits: 17},
		{MinSize: 32, MaxSize: 1 << 20, AverageBits: 17},
		{MinSize: 1 << 20, MaxSize: 64 << 10, AverageBits: 17},
		{MinSize: 32 << 10, MaxSize: 64 << 10, AverageBits: 17},
	} {
		be := TestBackend(t)
		repo, err := New(be, Options{})
		rtest.OK(t, err)
		err = repo.Init(context.TODO(), restic.StableRepoVersion, rtest.TestPassword, &pol, bad)
		rtest.Assert(t, err != nil, "expected Init to fail for params %+v", bad)
	}
}

// newSizeClassRepo initializes a test repository with the given base
// parameters and size-class policy state and returns its chunker factory.
func newSizeClassRepo(t *testing.T, base restic.ChunkerParams) restic.ChunkerFactory {
	t.Helper()
	restic.TestDisableCheckPolynomial(t)
	be := TestBackend(t)
	repo, err := New(be, Options{})
	rtest.OK(t, err)
	pol := testChunkerPol
	rtest.OK(t, repo.Init(context.TODO(), restic.StableRepoVersion, rtest.TestPassword, &pol, base))
	return repo.ChunkerFactory()
}

// TestChunkerSizeClasses checks the automatic size-class policy with the
// default base parameters: files below 64 KiB use the smallest class, files
// below 1 MiB the middle class and larger files the base parameters. The
// decision depends only on the file size, so driving the same file again
// must produce identical cuts.
func TestChunkerSizeClasses(t *testing.T) {
	cf := newSizeClassRepo(t, restic.ChunkerParams{SizeClasses: true})
	rtest.Equals(t, int(chunker.MaxSize), cf.MaxChunkSize())

	pol := testChunkerPol
	classes := []struct {
		name     string
		size     int
		min, max uint
		bits     int
	}{
		{"< 64 KiB", 48 * 1024, 16 * 1024, 256 * 1024, 15},
		{"< 1 MiB", 300 * 1024, 32 * 1024, 512 * 1024, 16},
		{">= 1 MiB (base)", 3 * 1024 * 1024, uint(chunker.MinSize), uint(chunker.MaxSize), 20},
	}
	for _, c := range classes {
		data := genChunkerData(c.size)
		want := driveLibraryChunker(t, data, pol, c.min, c.max, c.bits)
		got := driveResticChunker(t, cf.NewChunker(), data)
		rtest.Equals(t, want, got)

		// identical file driven again must produce identical cuts
		rtest.Equals(t, got, driveResticChunker(t, cf.NewChunker(), data))
	}
}

// TestChunkerSizeClassesDisabled checks that repositories without the
// policy chunk every file with the base parameters, exactly like upstream.
func TestChunkerSizeClassesDisabled(t *testing.T) {
	cf := newSizeClassRepo(t, restic.ChunkerParams{})

	pol := testChunkerPol
	for _, size := range []int{48 * 1024, 300 * 1024, 3 * 1024 * 1024} {
		data := genChunkerData(size)
		want := driveLibraryChunker(t, data, pol, uint(chunker.MinSize), uint(chunker.MaxSize), 20)
		rtest.Equals(t, want, driveResticChunker(t, cf.NewChunker(), data))
	}
}

// TestChunkerSizeClassesBaseFiner checks that a size class is only used
// when the base average is coarser than the class average: a base that is
// already as fine or finer than a class ignores that class.
func TestChunkerSizeClassesBaseFiner(t *testing.T) {
	// base as fine as the smallest class: no class is ever used
	cf := newSizeClassRepo(t, restic.ChunkerParams{
		MinSize: 16 * 1024, MaxSize: 256 * 1024, AverageBits: 15, SizeClasses: true,
	})
	rtest.Equals(t, int(256*1024), cf.MaxChunkSize())

	pol := testChunkerPol
	for _, size := range []int{48 * 1024, 300 * 1024, 3 * 1024 * 1024} {
		data := genChunkerData(size)
		want := driveLibraryChunker(t, data, pol, 16*1024, 256*1024, 15)
		rtest.Equals(t, want, driveResticChunker(t, cf.NewChunker(), data))
	}

	// base coarser than the first class but as fine as the second: the
	// < 64 KiB class is used, the < 1 MiB one is not
	cf = newSizeClassRepo(t, restic.ChunkerParams{
		MinSize: 32 * 1024, MaxSize: 512 * 1024, AverageBits: 16, SizeClasses: true,
	})
	rtest.Equals(t, int(512*1024), cf.MaxChunkSize())

	small := genChunkerData(48 * 1024)
	rtest.Equals(t, driveLibraryChunker(t, small, pol, 16*1024, 256*1024, 15),
		driveResticChunker(t, cf.NewChunker(), small))

	middle := genChunkerData(300 * 1024)
	rtest.Equals(t, driveLibraryChunker(t, middle, pol, 32*1024, 512*1024, 16),
		driveResticChunker(t, cf.NewChunker(), middle))

	// base max smaller than a class max: MaxChunkSize must report the
	// class maximum so the buffer pools are sized correctly
	cf = newSizeClassRepo(t, restic.ChunkerParams{
		MinSize: 32 * 1024, MaxSize: 128 * 1024, AverageBits: 16, SizeClasses: true,
	})
	rtest.Equals(t, int(256*1024), cf.MaxChunkSize())
	rtest.Equals(t, driveLibraryChunker(t, small, pol, 16*1024, 256*1024, 15),
		driveResticChunker(t, cf.NewChunker(), small))
}
