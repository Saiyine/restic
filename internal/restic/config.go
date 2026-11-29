package restic

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/restic/restic/internal/errors"

	"github.com/restic/restic/internal/debug"

	"github.com/restic/chunker"
)

// Config contains the configuration for a repository.
type Config struct {
	Version           uint        `json:"version"`
	ID                string      `json:"id"`
	ChunkerPolynomial chunker.Pol `json:"chunker_polynomial"`

	// Chunker size parameters (extension of this fork). Zero values mean
	// the defaults: 512 KiB minimum, 8 MiB maximum and ~1 MiB average
	// chunk size.
	ChunkerMinSize     uint `json:"chunker_min_size,omitempty"`
	ChunkerMaxSize     uint `json:"chunker_max_size,omitempty"`
	ChunkerAverageBits int  `json:"chunker_average_bits,omitempty"`

	// ChunkerSizeClasses enables the automatic size-class chunking policy:
	// files smaller than 1 MiB are split into smaller chunks so that a few
	// modified bytes do not invalidate the whole file (extension of this
	// fork). The field is absent (false) in repositories that do not use
	// the policy, including all repositories created by upstream restic.
	ChunkerSizeClasses bool `json:"chunker_size_classes,omitempty"`
}

// ChunkerParams are the size parameters for the content-defined chunker of a
// new repository. Zero values select the library defaults: 512 KiB minimum,
// 8 MiB maximum and an average chunk size of ~1 MiB (20 bits).
type ChunkerParams struct {
	MinSize     uint
	MaxSize     uint
	AverageBits int
	// SizeClasses enables the automatic size-class chunking policy for the
	// new repository (see Config.ChunkerSizeClasses).
	SizeClasses bool
}

// IsZero reports whether all parameters are zero (use the defaults).
func (cp ChunkerParams) IsZero() bool {
	return cp.MinSize == 0 && cp.MaxSize == 0 && cp.AverageBits == 0
}

// check validates the parameters. Zero values (defaults) are valid, but
// partially specified or out-of-range values are rejected.
func (cp ChunkerParams) check() error {
	if cp.IsZero() {
		return nil
	}
	if cp.MinSize == 0 || cp.MaxSize == 0 || cp.AverageBits == 0 {
		return fmt.Errorf("chunker parameters must be given together: min size, max size and average bits")
	}
	// the chunker keeps a 64 byte sliding window; the min size must leave room for it
	if cp.MinSize < 64 {
		return fmt.Errorf("chunker min size must be at least 64 bytes, got %d", cp.MinSize)
	}
	if cp.MinSize >= cp.MaxSize {
		return fmt.Errorf("chunker min size (%d) must be smaller than the max size (%d)", cp.MinSize, cp.MaxSize)
	}
	if cp.AverageBits < 8 || cp.AverageBits > 24 {
		return fmt.Errorf("chunker average bits must be between 8 and 24 (average chunk size 2^N bytes), got %d", cp.AverageBits)
	}
	avg := uint(1) << uint(cp.AverageBits)
	if avg < cp.MinSize || avg > cp.MaxSize {
		return fmt.Errorf("average chunk size 2^%d (%d bytes) must be within the min and max chunk sizes (%d to %d bytes)", cp.AverageBits, avg, cp.MinSize, cp.MaxSize)
	}
	return nil
}

const MinRepoVersion = 1
const MaxRepoVersion = 2

// StableRepoVersion is the version that is written to the config when a repository
// is newly created with Init().
const StableRepoVersion = 2

// CreateConfig creates a config file with a randomly selected polynomial and
// ID. chunkerParams may be zero to select the default chunker sizes.
func CreateConfig(version uint, pol *chunker.Pol, chunkerParams ChunkerParams) (Config, error) {
	var (
		err error
		cfg Config
	)

	if err := chunkerParams.check(); err != nil {
		return Config{}, err
	}

	if pol == nil {
		cfg.ChunkerPolynomial, err = chunker.RandomPolynomial()
		if err != nil {
			return Config{}, errors.Wrap(err, "chunker.RandomPolynomial")
		}
	} else {
		cfg.ChunkerPolynomial = *pol
	}

	cfg.ID = NewRandomID().String()
	cfg.Version = version

	cfg.ChunkerMinSize = chunkerParams.MinSize
	cfg.ChunkerMaxSize = chunkerParams.MaxSize
	cfg.ChunkerAverageBits = chunkerParams.AverageBits
	cfg.ChunkerSizeClasses = chunkerParams.SizeClasses

	debug.Log("New config: %#v", cfg)
	return cfg, nil
}

var checkPolynomial = true
var checkPolynomialOnce sync.Once

// TestDisableCheckPolynomial disables the check that the polynomial used for
// the chunker.
func TestDisableCheckPolynomial(t testing.TB) {
	t.Logf("disabling check of the chunker polynomial")
	checkPolynomialOnce.Do(func() {
		checkPolynomial = false
	})
}

// LoadConfig returns loads, checks and returns the config for a repository.
func LoadConfig(ctx context.Context, r LoaderUnpacked) (Config, error) {
	var (
		cfg Config
	)

	err := LoadJSONUnpacked(ctx, r, ConfigFile, ID{}, &cfg)
	if err != nil {
		return Config{}, err
	}

	if cfg.Version < MinRepoVersion || cfg.Version > MaxRepoVersion {
		return Config{}, errors.Errorf("unsupported repository version %v", cfg.Version)
	}

	if checkPolynomial {
		if !cfg.ChunkerPolynomial.Irreducible() {
			return Config{}, errors.New("invalid chunker polynomial")
		}
	}

	return cfg, nil
}

func SaveConfig(ctx context.Context, r SaverUnpacked[FileType], cfg Config) error {
	_, err := SaveJSONUnpacked(ctx, r, ConfigFile, cfg)
	return err
}
