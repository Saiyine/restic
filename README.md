# ⚠️ WARNING: UNOFFICIAL "VIBE-CODED" FORK — USE AT YOUR OWN RISK

> **This is an unofficial fork of [restic](https://github.com/restic/restic)
> that adds experimental features not present in upstream restic (notably
> `restic backup --migrate`, described [below](#in-place-backup-of-archive-files-this-fork-only)).**
>
> **This fork was developed substantially with the help of AI coding agents
> ("vibe coding"). While the added code is tested by the fork's maintainer,
> it has NOT been audited or reviewed by the upstream restic project or by
> any independent security or code reviewer.**
>
> **We do NOT recommend using this fork for important data without first
> testing it thoroughly on a non-critical copy of your data, running
> `restic check` on the resulting snapshots, and verifying that
> `restic restore` reproduces every file byte-for-byte, including
> permissions and timestamps.**
>
> **If your data is critical, use the
> [official restic releases](https://restic.net) instead.**
>
> By using this fork you accept all associated risks. The upstream project
> does not support, endorse or review this fork.

[![Documentation](https://readthedocs.org/projects/restic/badge/?version=latest)](https://restic.readthedocs.io/en/latest/?badge=latest)
[![Build Status](https://github.com/restic/restic/workflows/test/badge.svg)](https://github.com/restic/restic/actions?query=workflow%3Atest)
[![Go Report Card](https://goreportcard.com/badge/github.com/restic/restic)](https://goreportcard.com/report/github.com/restic/restic)

# Introduction

restic is a backup program that is fast, efficient and secure. It supports the three major operating systems (Linux, macOS, Windows) and a few smaller ones (FreeBSD, OpenBSD).

For detailed usage and installation instructions check out the [documentation](https://restic.readthedocs.io/en/latest).

You can ask questions in our [Discourse forum](https://forum.restic.net).

# In-place backup of archive files (this fork only)

This fork adds a `--migrate` option to the `backup` command that backs up
the contents of archive files **in place, without extracting them to
disk**:

```sh
restic backup --migrate data.zip --migrate data.tar.gz
```

Supported formats (each archive's format is detected from its content, and
zip, 7z and tar archives can be combined freely in a single backup):

- **zip** — stored and deflate-compressed entries
- **7z** — the common compression methods (LZMA, LZMA2, Zstd, Deflate,
  Bzip2, LZ4, Brotli, PPMD, Delta, the BCJ filters and stored data)
- **tar** — plain, or compressed with gzip, xz, bzip2 or zstd; a
  compressed file that does not contain a tar archive is backed up as a
  single file named after the archive (e.g. `report.gz` becomes
  `/report`)

Entries are stored in the snapshot with the paths they have inside the
archives, preserving permissions and timestamps. Entry contents are
decompressed on the fly while the backup runs, so memory usage stays
bounded no matter how large the archives are. `restic restore` reproduces
the entries byte for byte, including symbolic links, hard links, the PAX
`atime`/`ctime` records and the `SCHILY.xattr.*` extended attributes when
the archive stores them. With `-v`, the backup prints one line per archive
with the detected format and the number of entries indexed and skipped.

This feature is **not part of upstream restic**; it is documented in the
[backup documentation](doc/040_backup.rst) of this fork.

# Configurable chunk sizes (this fork only)

This fork adds `--chunker-min`, `--chunker-max` and `--chunker-avg-bits`
options to `restic init` to choose the chunk sizes of a *new* repository.
By default restic splits files into chunks of 512 KiB–8 MiB (average
~1 MiB); these options make that configurable:

```sh
restic init --chunker-min 65536 --chunker-max 1048576 --chunker-avg-bits 17
```

Smaller chunks improve deduplication when files differ only in small,
scattered parts (e.g. repeated database dumps with a few modified bytes),
at the cost of a larger repository index. The options must be given
together, and `--copy-chunker-params` now copies the chunk sizes from the
secondary repository together with the chunker polynomial.

# Automatic chunk size classes (this fork only)

By default, restic splits every file into chunks of 512 KiB–8 MiB. That
works well for large files, but a 300 KiB file that only changes in its
first few hundred bytes (a timestamp, a sequence number, a header) is a
single chunk, so the whole file is re-stored on every backup.

This fork adds an **automatic policy, enabled by default for new
repositories**: the chunker parameters depend on the file's size, which
is stable across backup runs, so identical files are always split the
same way and deduplication between snapshots keeps working:

| file size     | chunker parameters              |
|---------------|---------------------------------|
| below 64 KiB  | 16 KiB–256 KiB, average 32 KiB  |
| below 1 MiB   | 32 KiB–512 KiB, average 64 KiB  |
| 1 MiB and up  | the repository's base parameters |

A size class is only used when it is finer than the base parameters, so
a repository initialized with `--chunker-avg-bits 15` or lower (already
as fine as the smallest class) ignores the policy entirely. The policy
can be turned off with `--no-chunker-size-classes`; the flag is also
copied by `--copy-chunker-params`. Existing repositories are unaffected
(the flag is stored in the repository config and absent by default).

## Quick start

Once you've [installed](https://restic.readthedocs.io/en/latest/020_installation.html) restic, start
off with creating a repository for your backups:

    $ restic init --repo /tmp/backup
    enter password for new backend:
    enter password again:
    created restic backend 085b3c76b9 at /tmp/backup
    Please note that knowledge of your password is required to access the repository.
    Losing your password means that your data is irrecoverably lost.

and add some data:

    $ restic --repo /tmp/backup backup ~/work
    enter password for repository:
    scan [/home/user/work]
    scanned 764 directories, 1816 files in 0:00
    [0:29] 100.00%  54.732 MiB/s  1.582 GiB / 1.582 GiB  2580 / 2580 items  0 errors  ETA 0:00
    duration: 0:29, 54.47MiB/s
    snapshot 40dc1520 saved

Next you can either use `restic restore` to restore files or use `restic
mount` to mount the repository via fuse and browse the files from previous
snapshots.

For more options check out the [online documentation](https://restic.readthedocs.io/en/latest/).

# Backends

Saving a backup on the same machine is nice but not a real backup strategy.
Therefore, restic supports the following backends for storing backups natively:

- [Local directory](https://restic.readthedocs.io/en/latest/030_preparing_a_new_repo.html#local)
- [sftp server (via SSH)](https://restic.readthedocs.io/en/latest/030_preparing_a_new_repo.html#sftp)
- [HTTP REST server](https://restic.readthedocs.io/en/latest/030_preparing_a_new_repo.html#rest-server) ([protocol](https://restic.readthedocs.io/en/latest/100_references.html#rest-backend), [rest-server](https://github.com/restic/rest-server))
- [Amazon S3](https://restic.readthedocs.io/en/latest/030_preparing_a_new_repo.html#amazon-s3) (or any other S3-compatible storage)
- [OpenStack Swift](https://restic.readthedocs.io/en/latest/030_preparing_a_new_repo.html#openstack-swift)
- [BackBlaze B2](https://restic.readthedocs.io/en/latest/030_preparing_a_new_repo.html#backblaze-b2)
- [Microsoft Azure Blob Storage](https://restic.readthedocs.io/en/latest/030_preparing_a_new_repo.html#microsoft-azure-blob-storage)
- [Google Cloud Storage](https://restic.readthedocs.io/en/latest/030_preparing_a_new_repo.html#google-cloud-storage)
- And many other services via the [rclone](https://rclone.org) [Backend](https://restic.readthedocs.io/en/latest/030_preparing_a_new_repo.html#other-services-via-rclone)

# Design Principles

Restic is a program that does backups right and was designed with the
following principles in mind:

-  **Easy**: Doing backups should be a frictionless process, otherwise
   you might be tempted to skip it. Restic should be easy to configure
   and use, so that, in the event of a data loss, you can just restore
   it. Likewise, restoring data should not be complicated.

-  **Fast**: Backing up your data with restic should only be limited by
   your network or hard disk bandwidth so that you can backup your files
   every day. Nobody does backups if it takes too much time. Restoring
   backups should only transfer data that is needed for the files that
   are to be restored, so that this process is also fast.

-  **Verifiable**: Much more important than backup is restore, so restic
   enables you to easily verify that all data can be restored.

-  **Secure**: Restic uses cryptography to guarantee confidentiality and
   integrity of your data. The location the backup data is stored is
   assumed not to be a trusted environment (e.g. a shared space where
   others like system administrators are able to access your backups).
   Restic is built to secure your data against such attackers.

-  **Efficient**: With the growth of data, additional snapshots should
   only take the storage of the actual increment. Even more, duplicate
   data should be de-duplicated before it is actually written to the
   storage back end to save precious backup space.

# Reproducible Builds

The binaries released with each restic version starting at 0.6.1 are
[reproducible](https://reproducible-builds.org/), which means that you can
reproduce a byte identical version from the source code for that
release. Instructions on how to do that are contained in the
[builder repository](https://github.com/restic/builder).

# News

You can follow the restic project on Mastodon [@restic](https://fosstodon.org/@restic) or subscribe to
the [project blog](https://restic.net/blog/).

# License

Restic is licensed under [BSD 2-Clause License](https://opensource.org/licenses/BSD-2-Clause). You can find the
complete text in [`LICENSE`](LICENSE).

# Contributing

See our [contributing guide](CONTRIBUTING.md) and [documentation for restic development](doc/090_participating.rst).

# Sponsorship

Backend integration tests for Google Cloud Storage and Microsoft Azure Blob
Storage are sponsored by [AppsCode](https://appscode.com)!

[![Sponsored by AppsCode](https://cdn.appscode.com/images/logo/appscode/ac-logo-color.png)](https://appscode.com)
