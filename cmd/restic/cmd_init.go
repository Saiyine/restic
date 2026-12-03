package main

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/restic/chunker"
	"github.com/restic/restic/internal/backend/location"
	"github.com/restic/restic/internal/errors"
	"github.com/restic/restic/internal/global"
	"github.com/restic/restic/internal/restic"
	"github.com/restic/restic/internal/ui"
	"github.com/restic/restic/internal/ui/progress"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func newInitCommand(globalOptions *global.Options) *cobra.Command {
	var opts InitOptions

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Initialize a new repository",
		Long: `
The "init" command initializes a new repository.

EXIT STATUS
===========

Exit status is 0 if the command was successful.
Exit status is 1 if there was any error.
`,
		GroupID:           cmdGroupDefault,
		DisableAutoGenTag: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runInit(cmd.Context(), opts, *globalOptions, args, globalOptions.Term)
		},
	}
	opts.AddFlags(cmd.Flags())
	return cmd
}

// InitOptions bundles all options for the init command.
type InitOptions struct {
	global.SecondaryRepoOptions
	CopyChunkerParameters bool
	RepositoryVersion     string
	ChunkerMinSize        uint
	ChunkerMaxSize        uint
	ChunkerAverageBits    int
	NoChunkerSizeClasses  bool
}

func (opts *InitOptions) AddFlags(f *pflag.FlagSet) {
	opts.SecondaryRepoOptions.AddFlags(f, "secondary", "to copy chunker parameters from")
	f.BoolVar(&opts.CopyChunkerParameters, "copy-chunker-params", false, "copy chunker parameters from the secondary repository (useful with the copy command)")
	f.StringVar(&opts.RepositoryVersion, "repository-version", "stable", "repository format version to use, allowed values are a format version, 'latest' and 'stable'")
	f.UintVar(&opts.ChunkerMinSize, "chunker-min", 0, "minimum chunk size in bytes (default: 512 KiB); requires --chunker-max and --chunker-avg-bits")
	f.UintVar(&opts.ChunkerMaxSize, "chunker-max", 0, "maximum chunk size in bytes (default: 8 MiB); requires --chunker-min and --chunker-avg-bits")
	f.IntVar(&opts.ChunkerAverageBits, "chunker-avg-bits", 0, "average chunk size as exponent, i.e. 2^N bytes on average (default: 20, ~1 MiB); requires --chunker-min and --chunker-max")
	f.BoolVar(&opts.NoChunkerSizeClasses, "no-chunker-size-classes", false, "disable the automatic chunk size classes for files smaller than 1 MiB")
}

func runInit(ctx context.Context, opts InitOptions, gopts global.Options, args []string, term ui.Terminal) error {
	if len(args) > 0 {
		return errors.Fatal("the init command expects no arguments, only options - please see `restic help init` for usage and flags")
	}

	printer := progress.NewTerminalPrinter(gopts.JSON, gopts.Verbosity, term)

	var version uint
	switch opts.RepositoryVersion {
	case "latest", "":
		version = restic.MaxRepoVersion
	case "stable":
		version = restic.StableRepoVersion
	default:
		v, err := strconv.ParseUint(opts.RepositoryVersion, 10, 32)
		if err != nil {
			return errors.Fatal("invalid repository version")
		}
		version = uint(v)
	}

	chunkerPolynomial, chunkerParams, err := readChunkerParameters(ctx, opts, gopts, printer)
	if err != nil {
		return err
	}

	s, err := global.CreateRepository(ctx, gopts, version, chunkerPolynomial, chunkerParams, printer)
	if err != nil {
		return errors.Fatalf("%s", err)
	}

	if !gopts.JSON {
		id := s.Config().ID
		printer.P("created restic repository %v at %s", id.Str(), location.StripPassword(gopts.Backends, gopts.Repo))
		if opts.CopyChunkerParameters && chunkerPolynomial != nil {
			printer.P(" with chunker parameters copied from secondary repository")
		}
		if !chunkerParams.IsZero() {
			printer.P(" with custom chunker sizes: min %d bytes, max %d bytes, avg 2^%d bytes",
				chunkerParams.MinSize, chunkerParams.MaxSize, chunkerParams.AverageBits)
		}
		if chunkerParams.SizeClasses {
			printer.P(" with automatic chunk size classes for files smaller than 1 MiB")
		}
		printer.P("")
		printer.P("Please note that knowledge of your password is required to access")
		printer.P("the repository. Losing your password means that your data is")
		printer.P("irrecoverably lost.")

	} else {
		status := initSuccess{
			MessageType: "initialized",
			ID:          s.Config().ID.String(),
			Repository:  location.StripPassword(gopts.Backends, gopts.Repo),
		}
		return json.NewEncoder(gopts.Term.OutputWriter()).Encode(status)
	}

	return nil
}

// readChunkerParameters returns the chunker polynomial and size parameters
// for the new repository. When --copy-chunker-params is set, both are copied
// from the secondary repository (size parameters are zero for repositories
// created without custom sizes). Otherwise, the polynomial is randomly
// generated and the size parameters come from the --chunker-* flags.
func readChunkerParameters(ctx context.Context, opts InitOptions, gopts global.Options, printer restic.Printer) (*chunker.Pol, restic.ChunkerParams, error) {
	if opts.CopyChunkerParameters {
		if opts.ChunkerMinSize != 0 || opts.ChunkerMaxSize != 0 || opts.ChunkerAverageBits != 0 {
			return nil, restic.ChunkerParams{}, errors.Fatal("chunker size parameters cannot be given together with --copy-chunker-params")
		}
		if opts.NoChunkerSizeClasses {
			return nil, restic.ChunkerParams{}, errors.Fatal("the chunker size class policy cannot be disabled together with --copy-chunker-params; it is copied from the secondary repository")
		}

		otherGopts, _, err := opts.SecondaryRepoOptions.FillGlobalOpts(ctx, gopts, "secondary")
		if err != nil {
			return nil, restic.ChunkerParams{}, err
		}

		otherRepo, err := global.OpenRepository(ctx, otherGopts, printer)
		if err != nil {
			return nil, restic.ChunkerParams{}, err
		}

		cfg := otherRepo.Config()
		pol := cfg.ChunkerPolynomial
		params := restic.ChunkerParams{
			MinSize:     cfg.ChunkerMinSize,
			MaxSize:     cfg.ChunkerMaxSize,
			AverageBits: cfg.ChunkerAverageBits,
			SizeClasses: cfg.ChunkerSizeClasses,
		}
		return &pol, params, nil
	}

	if opts.Repo != "" || opts.RepositoryFile != "" || opts.LegacyRepo != "" || opts.LegacyRepositoryFile != "" {
		return nil, restic.ChunkerParams{}, errors.Fatal("Secondary repository must only be specified when copying the chunker parameters")
	}

	return nil, restic.ChunkerParams{
		MinSize:     opts.ChunkerMinSize,
		MaxSize:     opts.ChunkerMaxSize,
		AverageBits: opts.ChunkerAverageBits,
		SizeClasses: !opts.NoChunkerSizeClasses,
	}, nil
}

type initSuccess struct {
	MessageType string `json:"message_type"` // "initialized"
	ID          string `json:"id"`
	Repository  string `json:"repository"`
}
