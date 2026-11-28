package repository

import (
	"github.com/restic/chunker"
	"github.com/restic/restic/internal/restic"
)

type baseChunker struct {
	bc  *chunker.BaseChunker
	pol chunker.Pol

	minSize uint
	maxSize uint
	avgBits int
}

func (c *baseChunker) Reset() {
	c.bc.Reset(c.pol, chunker.WithBaseBoundaries(c.minSize, c.maxSize), chunker.WithBaseAverageBits(c.avgBits))
}

func (c *baseChunker) NextSplitPoint(buf []byte) int {
	return c.bc.NextSplitPoint(buf)
}

type chunkerFactory struct {
	pol       chunker.Pol
	zeroChunk func() restic.ID

	minSize uint
	maxSize uint
	avgBits int
}

func newChunkerFactory(r *Repository) *chunkerFactory {
	cfg := r.Config()
	// 20 bits is the chunker library default (average chunk size ~1 MiB).
	minSize, maxSize, avgBits := uint(chunker.MinSize), uint(chunker.MaxSize), 20
	if cfg.ChunkerMinSize > 0 && cfg.ChunkerMaxSize > 0 && cfg.ChunkerAverageBits > 0 {
		minSize = cfg.ChunkerMinSize
		maxSize = cfg.ChunkerMaxSize
		avgBits = cfg.ChunkerAverageBits
	}
	return &chunkerFactory{
		pol:       cfg.ChunkerPolynomial,
		zeroChunk: r.zeroChunk,
		minSize:   minSize,
		maxSize:   maxSize,
		avgBits:   avgBits,
	}
}

func (f *chunkerFactory) NewChunker() restic.Chunker {
	return &baseChunker{
		bc:      chunker.NewBase(f.pol, chunker.WithBaseBoundaries(f.minSize, f.maxSize), chunker.WithBaseAverageBits(f.avgBits)),
		pol:     f.pol,
		minSize: f.minSize,
		maxSize: f.maxSize,
		avgBits: f.avgBits,
	}
}

func (f *chunkerFactory) MaxChunkSize() int {
	return int(f.maxSize)
}

func (f *chunkerFactory) ZeroChunk() restic.ID {
	return f.zeroChunk()
}

func (r *Repository) ChunkerFactory() restic.ChunkerFactory {
	return newChunkerFactory(r)
}
