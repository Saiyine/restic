package restic_test

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/restic/chunker"
	"github.com/restic/restic/internal/restic"
	rtest "github.com/restic/restic/internal/test"
)

type saver struct {
	fn func(restic.FileType, []byte) (restic.ID, error)
}

func (s saver) SaveUnpacked(_ context.Context, t restic.FileType, buf []byte) (restic.ID, error) {
	return s.fn(t, buf)
}

func (s saver) Connections() uint {
	return 2
}

type loader struct {
	fn func(restic.FileType, restic.ID) ([]byte, error)
}

func (l loader) LoadUnpacked(_ context.Context, t restic.FileType, id restic.ID) (data []byte, err error) {
	return l.fn(t, id)
}

func (l loader) Connections() uint {
	return 2
}

func TestConfig(t *testing.T) {
	var resultBuf []byte
	save := func(tpe restic.FileType, buf []byte) (restic.ID, error) {
		rtest.Assert(t, tpe == restic.ConfigFile,
			"wrong backend type: got %v, wanted %v",
			tpe, restic.ConfigFile)

		resultBuf = buf
		return restic.ID{}, nil
	}

	cfg1, err := restic.CreateConfig(restic.MaxRepoVersion, nil, restic.ChunkerParams{})
	rtest.OK(t, err)

	err = restic.SaveConfig(context.TODO(), saver{save}, cfg1)
	rtest.OK(t, err)

	load := func(tpe restic.FileType, id restic.ID) ([]byte, error) {
		rtest.Assert(t, tpe == restic.ConfigFile,
			"wrong backend type: got %v, wanted %v",
			tpe, restic.ConfigFile)

		return resultBuf, nil
	}

	cfg2, err := restic.LoadConfig(context.TODO(), loader{load})
	rtest.OK(t, err)

	rtest.Assert(t, cfg1 == cfg2,
		"configs aren't equal: %v != %v", cfg1, cfg2)
}

func TestLoadConfigRejectsInvalidID(t *testing.T) {
	load := func(tpe restic.FileType, id restic.ID) ([]byte, error) {
		return []byte(`{"version":1,"id":"not-an-id","chunker_polynomial":{"a":1,"b":2}}`), nil
	}
	_, err := restic.LoadConfig(context.TODO(), loader{load})
	rtest.Assert(t, err != nil, "invalid repository id was accepted")
}

func TestCreateConfigChunkerParams(t *testing.T) {
	pol := chunker.Pol(0x3DA3358B4DC173)

	// zero params keep the config fields empty (default chunker)
	cfg, err := restic.CreateConfig(restic.MaxRepoVersion, &pol, restic.ChunkerParams{})
	rtest.OK(t, err)
	rtest.Equals(t, uint(0), cfg.ChunkerMinSize)
	rtest.Equals(t, uint(0), cfg.ChunkerMaxSize)
	rtest.Equals(t, 0, cfg.ChunkerAverageBits)
	rtest.Equals(t, false, cfg.ChunkerSizeClasses)

	params := restic.ChunkerParams{MinSize: 64 << 10, MaxSize: 1 << 20, AverageBits: 17, SizeClasses: true}
	cfg, err = restic.CreateConfig(restic.MaxRepoVersion, &pol, params)
	rtest.OK(t, err)
	rtest.Equals(t, params.MinSize, cfg.ChunkerMinSize)
	rtest.Equals(t, params.MaxSize, cfg.ChunkerMaxSize)
	rtest.Equals(t, params.AverageBits, cfg.ChunkerAverageBits)
	rtest.Equals(t, true, cfg.ChunkerSizeClasses)

	// the parameters survive a JSON round-trip...
	b, err := json.Marshal(cfg)
	rtest.OK(t, err)
	var cfg3 restic.Config
	rtest.OK(t, json.Unmarshal(b, &cfg3))
	rtest.Equals(t, cfg, cfg3)

	// ...and are omitted from the JSON when zero, so existing configs
	// are unchanged
	b0, err := json.Marshal(func() restic.Config {
		c, err := restic.CreateConfig(restic.MaxRepoVersion, &pol, restic.ChunkerParams{})
		rtest.OK(t, err)
		return c
	}())
	rtest.OK(t, err)
	rtest.Assert(t, !bytes.Contains(b0, []byte("chunker_min_size")),
		"zero chunker params must be omitted from the JSON, got %s", b0)
	rtest.Assert(t, !bytes.Contains(b0, []byte("chunker_size_classes")),
		"the size class policy must be omitted from the JSON when disabled, got %s", b0)

	// invalid combinations are rejected
	invalid := []restic.ChunkerParams{
		{MinSize: 64 << 10},
		{MaxSize: 1 << 20},
		{AverageBits: 17},
		{MinSize: 32, MaxSize: 1 << 20, AverageBits: 17},
		{MinSize: 1 << 20, MaxSize: 64 << 10, AverageBits: 17},
		{MinSize: 64 << 10, MaxSize: 1 << 20, AverageBits: 3},
		{MinSize: 64 << 10, MaxSize: 1 << 20, AverageBits: 30},
		{MinSize: 1 << 20, MaxSize: 1 << 22, AverageBits: 17},
		{MinSize: 32 << 10, MaxSize: 64 << 10, AverageBits: 17},
	}
	for _, cp := range invalid {
		_, err := restic.CreateConfig(restic.MaxRepoVersion, &pol, cp)
		rtest.Assert(t, err != nil, "expected an error for %+v", cp)
	}
}
