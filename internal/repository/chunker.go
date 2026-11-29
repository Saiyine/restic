package repository

import (
	"github.com/restic/chunker"
	"github.com/restic/restic/internal/restic"
)

// sizeClass holds the chunker parameters for files smaller than Limit.
type sizeClass struct {
	limit uint64 // file sizes < limit use this class
	min   uint
	max   uint
	bits  int
}

// sizeClasses is the automatic size-class policy (extension of this fork).
// Files smaller than 1 MiB are split into smaller chunks than the base
// parameters, so that a few modified bytes (for example a volatile header)
// do not invalidate the whole file. The decision depends only on the file
// size, which is stable across backup runs, so identical files are always
// split the same way and deduplicate between snapshots and repositories.
var sizeClasses = []sizeClass{
	{limit: 64 * 1024, min: 16 * 1024, max: 256 * 1024, bits: 15}, // < 64 KiB
	{limit: 1 << 20, min: 32 * 1024, max: 512 * 1024, bits: 16},   // < 1 MiB
	// files >= 1 MiB use the base parameters
}

type chunkerParams struct {
	min  uint
	max  uint
	bits int
}

type baseChunker struct {
	bc  *chunker.BaseChunker
	pol chunker.Pol

	base        chunkerParams
	sizeClasses bool
}

// paramsForSize returns the chunker parameters to use for a file of the
// given size. A size class is only used when the policy is enabled and its
// average chunk size is smaller than the base one; a base configuration
// that is already as fine or finer than a class ignores that class.
func (c *baseChunker) paramsForSize(fileSize int64) chunkerParams {
	if !c.sizeClasses {
		return c.base
	}
	if fileSize < 0 {
		fileSize = 0
	}
	for _, cl := range sizeClasses {
		if uint64(fileSize) < cl.limit && c.base.bits > cl.bits {
			return chunkerParams{min: cl.min, max: cl.max, bits: cl.bits}
		}
	}
	return c.base
}

func (c *baseChunker) Reset(fileSize int64) {
	p := c.paramsForSize(fileSize)
	c.bc.Reset(c.pol, chunker.WithBaseBoundaries(p.min, p.max), chunker.WithBaseAverageBits(p.bits))
}

func (c *baseChunker) NextSplitPoint(buf []byte) int {
	return c.bc.NextSplitPoint(buf)
}

type chunkerFactory struct {
	pol       chunker.Pol
	zeroChunk func() restic.ID

	base        chunkerParams
	sizeClasses bool
}

func newChunkerFactory(r *Repository) *chunkerFactory {
	cfg := r.Config()
	// 20 bits is the chunker library default (average chunk size ~1 MiB).
	base := chunkerParams{min: uint(chunker.MinSize), max: uint(chunker.MaxSize), bits: 20}
	if cfg.ChunkerMinSize > 0 && cfg.ChunkerMaxSize > 0 && cfg.ChunkerAverageBits > 0 {
		base = chunkerParams{min: cfg.ChunkerMinSize, max: cfg.ChunkerMaxSize, bits: cfg.ChunkerAverageBits}
	}
	return &chunkerFactory{
		pol:         cfg.ChunkerPolynomial,
		zeroChunk:   r.zeroChunk,
		base:        base,
		sizeClasses: cfg.ChunkerSizeClasses,
	}
}

func (f *chunkerFactory) NewChunker() restic.Chunker {
	return &baseChunker{
		bc:          chunker.NewBase(f.pol, chunker.WithBaseBoundaries(f.base.min, f.base.max), chunker.WithBaseAverageBits(f.base.bits)),
		pol:         f.pol,
		base:        f.base,
		sizeClasses: f.sizeClasses,
	}
}

// MaxChunkSize reports the largest chunk any file can produce, which is used
// to size the output buffer pools. With the size-class policy enabled this
// may be larger than the base maximum.
func (f *chunkerFactory) MaxChunkSize() int {
	m := int(f.base.max)
	if f.sizeClasses {
		for _, cl := range sizeClasses {
			if f.base.bits > cl.bits && int(cl.max) > m {
				m = int(cl.max)
			}
		}
	}
	return m
}

func (f *chunkerFactory) ZeroChunk() restic.ID {
	return f.zeroChunk()
}

func (r *Repository) ChunkerFactory() restic.ChunkerFactory {
	return newChunkerFactory(r)
}
