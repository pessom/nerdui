// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/pkg/identifiers"
	"github.com/containerd/containerd/v2/pkg/namespaces"
	"github.com/containerd/errdefs"
	pathrs "github.com/cyphar/filepath-securejoin/pathrs-lite"
	"golang.org/x/sys/unix"
)

// rootOf is the filesystem of a container's process as the host sees it, with its mounts.
func rootOf(pid uint32) string { return procRoot + "/" + strconv.FormatUint(uint64(pid), 10) + "/root" }

// openIn opens p inside the container's root like the container would resolve it: absolute
// symlinks and ".." stay inside (openat2 RESOLVE_IN_ROOT). The handle is O_PATH.
func openIn(root, p string) (*os.File, error) {
	h, err := pathrs.OpenInRoot(root, p)
	if err != nil {
		return nil, containerFileErr(p, err)
	}
	return h, nil
}

func containerFileErr(p string, err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, unix.ENOENT):
		return fmt.Errorf("%w: %s does not exist", errdefs.ErrNotFound, p)
	case errors.Is(err, fs.ErrPermission), errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM):
		return fmt.Errorf("%w: %s: permission denied", errdefs.ErrPermissionDenied, p)
	case errors.Is(err, unix.ENOTDIR):
		return fmt.Errorf("%w: %s is not a directory", errdefs.ErrInvalidArgument, p)
	case errors.Is(err, unix.EISDIR):
		return fmt.Errorf("%w: %s is a directory", errdefs.ErrInvalidArgument, p)
	case errors.Is(err, unix.ELOOP):
		return fmt.Errorf("%w: %s is a symlink", errdefs.ErrInvalidArgument, p)
	}
	return err
}

// dirRoot opens the directory p as an os.Root, through the procfs link of its handle, so that
// listings and archives reuse the code of volume files and stay inside it.
func dirRoot(root, p string) (*os.Root, error) {
	h, err := openIn(root, p)
	if err != nil {
		return nil, err
	}
	defer h.Close() //nolint:errcheck // O_PATH handle
	fi, err := h.Stat()
	if err != nil {
		return nil, containerFileErr(p, err)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%w: %s is not a directory", errdefs.ErrInvalidArgument, p)
	}
	r, err := os.OpenRoot("/proc/self/fd/" + strconv.Itoa(int(h.Fd())))
	if err != nil {
		return nil, containerFileErr(p, err)
	}
	return r, nil
}

// openRegularIn opens a regular file for reading.
func openRegularIn(root, p string) (*os.File, fs.FileInfo, error) {
	h, err := openIn(root, p)
	if err != nil {
		return nil, nil, err
	}
	defer h.Close() //nolint:errcheck // O_PATH handle
	fi, err := h.Stat()
	if err != nil {
		return nil, nil, containerFileErr(p, err)
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%w: %s is not a regular file", errdefs.ErrInvalidArgument, p)
	}
	f, err := pathrs.Reopen(h, unix.O_RDONLY|unix.O_CLOEXEC)
	if err != nil {
		return nil, nil, containerFileErr(p, err)
	}
	return f, fi, nil
}

func (cf containerFiles) root(ctx context.Context, namespace, id string) (string, error) {
	pid, err := cf.taskPid(ctx, namespace, id)
	if err != nil {
		return "", err
	}
	return rootOf(pid), nil
}

// List lists a directory of the container, directories first.
func (cf containerFiles) List(ctx context.Context, namespace, id, dir string) ([]VolumeEntry, bool, error) {
	root, err := cf.root(ctx, namespace, id)
	if err != nil {
		return nil, false, err
	}
	return listIn(root, dir)
}

// listIn lists the directory dir of the filesystem at root.
func listIn(root, dir string) ([]VolumeEntry, bool, error) {
	p, err := containerPath(dir)
	if err != nil {
		return nil, false, err
	}
	d, err := dirRoot(root, p)
	if err != nil {
		return nil, false, err
	}
	defer d.Close() //nolint:errcheck // read-only
	f, err := d.Open(".")
	if err != nil {
		return nil, false, containerFileErr(p, err)
	}
	defer f.Close() //nolint:errcheck // read-only
	dirents, err := f.ReadDir(MaxVolumeEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, containerFileErr(p, err)
	}
	truncated := false
	if len(dirents) > MaxVolumeEntries {
		dirents, truncated = dirents[:MaxVolumeEntries], true
	}
	entries := make([]VolumeEntry, 0, len(dirents))
	for _, de := range dirents {
		fi, err := d.Lstat(de.Name())
		if err != nil {
			continue // removed meanwhile
		}
		e := entryOf(d, ".", fi)
		if e.Type == "symlink" {
			// Resolve as the container would: absolute targets are inside it.
			e.TargetType = ""
			if h, err := pathrs.OpenInRoot(root, path.Join(p, de.Name())); err == nil {
				if ti, err := h.Stat(); err == nil {
					switch {
					case ti.IsDir():
						e.TargetType = "dir"
					case ti.Mode().IsRegular():
						e.TargetType = "file"
					}
				}
				_ = h.Close()
			}
		}
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if (entries[i].Type == "dir") != (entries[j].Type == "dir") {
			return entries[i].Type == "dir"
		}
		return entries[i].Name < entries[j].Name
	})
	return entries, truncated, nil
}

// Preview reads the beginning of a regular file of the container.
func (cf containerFiles) Preview(ctx context.Context, namespace, id, file string) (VolumeFile, error) {
	root, err := cf.root(ctx, namespace, id)
	if err != nil {
		return VolumeFile{}, err
	}
	return previewIn(root, file)
}

func previewIn(root, file string) (VolumeFile, error) {
	p, err := containerPath(file)
	if err != nil {
		return VolumeFile{}, err
	}
	f, fi, err := openRegularIn(root, p)
	if err != nil {
		return VolumeFile{}, err
	}
	defer f.Close() //nolint:errcheck // read-only
	return previewOf(f, fi, p)
}

// pseudoFS are filesystems an archive skips: their files are generated by the kernel.
var pseudoFS = map[int64]bool{
	unix.PROC_SUPER_MAGIC: true, unix.SYSFS_MAGIC: true, unix.DEVPTS_SUPER_MAGIC: true,
	unix.CGROUP2_SUPER_MAGIC: true, unix.CGROUP_SUPER_MAGIC: true, unix.SECURITYFS_MAGIC: true,
	unix.DEBUGFS_MAGIC: true, unix.TRACEFS_MAGIC: true, unix.BPF_FS_MAGIC: true,
}

// Download opens a regular file, or a directory as a .tar.gz archive without the kernel's
// pseudo filesystems (/proc, /sys and the like).
func (cf containerFiles) Download(ctx context.Context, namespace, id, target string) (VolumeDownload, error) {
	root, err := cf.root(ctx, namespace, id)
	if err != nil {
		return VolumeDownload{}, err
	}
	return downloadIn(root, target)
}

func downloadIn(root, target string) (VolumeDownload, error) {
	p, err := containerPath(target)
	if err != nil {
		return VolumeDownload{}, err
	}
	h, err := openIn(root, p)
	if err != nil {
		return VolumeDownload{}, err
	}
	fi, err := h.Stat()
	_ = h.Close()
	if err != nil {
		return VolumeDownload{}, containerFileErr(p, err)
	}
	if fi.Mode().IsRegular() {
		f, fi, err := openRegularIn(root, p)
		if err != nil {
			return VolumeDownload{}, err
		}
		return VolumeDownload{
			Name: path.Base(p), Size: fi.Size(),
			Write: func(w io.Writer) error {
				_, err := io.Copy(w, f)
				return err
			},
			Close: f.Close,
		}, nil
	}
	if !fi.IsDir() {
		return VolumeDownload{}, fmt.Errorf("%w: %s is neither a file nor a directory", errdefs.ErrInvalidArgument, target)
	}
	d, err := dirRoot(root, p)
	if err != nil {
		return VolumeDownload{}, err
	}
	base := path.Base(p)
	if p == "/" {
		base = "root"
	}
	skip := func(rel string) bool {
		f, err := d.Open(rel)
		if err != nil {
			return true
		}
		defer f.Close() //nolint:errcheck // read-only
		var st unix.Statfs_t
		if err := unix.Fstatfs(int(f.Fd()), &st); err != nil {
			return true
		}
		return pseudoFS[int64(st.Type)] //nolint:unconvert // int32 on some platforms
	}
	return VolumeDownload{
		Name: base + ".tar.gz", Size: -1,
		Write: func(w io.Writer) error { return writeTarGz(d, ".", base, skip, w) },
		Close: d.Close,
	}, nil
}

// Upload writes a regular file into a directory of the container. The file is created by the
// host's root with mode 0644; an existing regular file of that name is replaced, a symlink or
// directory is not followed.
func (cf containerFiles) Upload(ctx context.Context, namespace, id, dir, name string, r io.Reader) (int64, error) {
	if err := uploadName(name); err != nil {
		return 0, err
	}
	root, err := cf.root(ctx, namespace, id)
	if err != nil {
		return 0, err
	}
	return uploadIn(root, dir, name, r)
}

func uploadIn(root, dir, name string, r io.Reader) (int64, error) {
	if err := uploadName(name); err != nil {
		return 0, err
	}
	p, err := containerPath(dir)
	if err != nil {
		return 0, err
	}
	h, err := openIn(root, p)
	if err != nil {
		return 0, err
	}
	defer h.Close() //nolint:errcheck // O_PATH handle
	d, err := pathrs.Reopen(h, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC)
	if err != nil {
		return 0, containerFileErr(p, err)
	}
	defer d.Close() //nolint:errcheck // read-only
	full := path.Join(p, name)
	dirfd := int(d.Fd())
	// Only a regular file is replaced: opening a pipe or a device could block or act.
	var st unix.Stat_t
	existed := unix.Fstatat(dirfd, name, &st, unix.AT_SYMLINK_NOFOLLOW) == nil
	if existed && st.Mode&unix.S_IFMT != unix.S_IFREG {
		return 0, fmt.Errorf("%w: %s exists and is not a regular file", errdefs.ErrInvalidArgument, full)
	}
	fd, err := unix.Openat(dirfd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_TRUNC|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0o644)
	if err != nil {
		return 0, containerFileErr(full, err)
	}
	// The descriptor is the file; its name is only shown in errors, which use full.
	f := os.NewFile(uintptr(fd), "upload")
	defer f.Close() //nolint:errcheck // checked below
	fail := func(n int64, err error) (int64, error) {
		_ = unix.Unlinkat(dirfd, name, 0) // no partial file
		return n, err
	}
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return fail(0, fmt.Errorf("%w: %s is not a regular file", errdefs.ErrInvalidArgument, full))
	}
	// A new file is readable by every user of the container, whatever nerdui's umask; a
	// replaced one keeps its mode.
	if !existed {
		if err := f.Chmod(0o644); err != nil {
			return fail(0, err)
		}
	}
	n, err := io.Copy(f, io.LimitReader(r, MaxUploadBytes+1))
	if err != nil {
		return fail(n, err)
	}
	if n > MaxUploadBytes {
		return fail(n, fmt.Errorf("%w: files larger than %d bytes cannot be uploaded", errdefs.ErrInvalidArgument, int64(MaxUploadBytes)))
	}
	if err := f.Close(); err != nil {
		return fail(n, err)
	}
	return n, nil
}

// containerPath turns an API path ("/", "/etc/app.conf") into a clean absolute one.
func containerPath(p string) (string, error) {
	if strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("%w: invalid path", errdefs.ErrInvalidArgument)
	}
	return path.Clean("/" + p), nil
}

// uploadName checks the name of an uploaded file: one path element.
func uploadName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") || len(name) > 255 {
		return fmt.Errorf("%w: invalid file name %q", errdefs.ErrInvalidArgument, name)
	}
	return nil
}

// taskPid returns the PID of a running or paused container's init process.
func (cf containerFiles) taskPid(ctx context.Context, namespace, id string) (uint32, error) {
	if err := identifiers.Validate(id); err != nil {
		return 0, fmt.Errorf("%w: container id: %w", errdefs.ErrInvalidArgument, err)
	}
	cl, err := cf.c.conn()
	if err != nil {
		return 0, err
	}
	ctx = namespaces.WithNamespace(ctx, namespace)
	ct, err := cl.LoadContainer(ctx, id)
	if err != nil {
		return 0, fmt.Errorf("load container %s: %w", id, classify(err))
	}
	task, err := ct.Task(ctx, nil)
	if err != nil {
		if errdefs.IsNotFound(err) {
			return 0, fmt.Errorf("%w: start the container to browse its files", errdefs.ErrFailedPrecondition)
		}
		return 0, fmt.Errorf("task of %s: %w", id, classify(err))
	}
	st, err := task.Status(ctx)
	if err != nil {
		return 0, fmt.Errorf("task of %s: %w", id, classify(err))
	}
	if st.Status != containerd.Running && st.Status != containerd.Paused {
		return 0, fmt.Errorf("%w: start the container to browse its files", errdefs.ErrFailedPrecondition)
	}
	return task.Pid(), nil
}
