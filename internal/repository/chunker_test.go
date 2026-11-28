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

// testChunkerData returns a deterministic 3 MiB test pattern.
func testChunkerData() []byte {
	data := make([]byte, 3*1024*1024)
	var x uint32 = 0x243F6A88
	for i := range data {
		x = x*1664525 + 1013904223
		data[i] = byte(x >> 24)
	}
	return data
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
// archiver does (512 KiB buffers and stateful NextSplitPoint calls) and
// returns the resulting chunk lengths.
func driveResticChunker(t *testing.T, ch restic.Chunker, data []byte) []int {
	t.Helper()
	const bufSize = 512 * 1024
	rd := &chunkerTestReader{data: data}
	buf := make([]byte, bufSize)
	bpos, bmax := 0, 0
	chunk := 0
	var lengths []int
	for {
		if bpos >= bmax {
			n, err := io.ReadFull(rd, buf)
			if err != nil && err != io.EOF {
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
	ch.Reset()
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
