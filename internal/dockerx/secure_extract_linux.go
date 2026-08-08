// Package dockerx provides Docker-related utilities.
//
// This file implements the secure filesystem extraction primitive for Linux.
//
// # Security Model
//
// The previous implementation used a "validate path, then write" pattern:
//
//	safeExtractPath() + os.OpenFile()
//
// That approach had a TOCTOU window between path resolution (filepath.EvalSymlinks)
// and the actual filesystem write.
//
// This implementation replaces that pattern with a descriptor-based traversal
// primitive. Security is enforced at two distinct layers:
//
//  1. Directory traversal — uses openat2(RESOLVE_BENEATH) when available.
//     This asks the kernel to resolve each path component relative to the root
//     fd and reject any resolution that would escape the root, atomically.
//     Relative internal symlinks are always followed. Absolute internal
//     symlinks (which resolve to a path within the root) are also followed
//     on compliant kernels (Linux >=5.6).
//
//     Fallback (openat2 unavailable): component-by-component openat, with
//     /proc/self/fd-based path verification after each open. This allows both
//     relative and absolute internal symlinks.
//
//  2. Final component creation — O_NOFOLLOW for regular file creation.
//     This prevents writing through a symlink at the exact write target.
//     Symlinks are created via symlinkat and hardlinks via linkat, both
//     relative to a secured parent fd.
//
// # RESOLVE_BENEATH Semantics Note
//
// RESOLVE_BENEATH instructs the kernel to reject path resolution that would
// escape the root fd. On mainline Linux 5.6+, absolute symlink targets that
// stay within the root fd are permitted. On WSL2 kernels (which implement a
// subset of openat2), RESOLVE_BENEATH may return EXDEV for absolute internal
// symlinks, triggering the /proc/self/fd fallback path. The fallback correctly
// handles both relative and absolute internal symlinks by following the
// symlink via openat and then verifying the resolved fd is within root
// via /proc/self/fd path comparison.
//
// # Platform
//
// This file is compiled only on Linux (build tag: go:build linux).
// The project is intentionally Linux-only: CI runs on ubuntu-latest,
// Docker daemon integration requires Linux, and no Windows/macOS build
// targets exist in the repository.
//
// # Platform
//
// This file is compiled only on Linux (build tag: go:build linux).
// The project is intentionally Linux-only: CI runs on ubuntu-latest,
// Docker daemon integration requires Linux, and no Windows/macOS build
// targets exist in the repository.

//go:build linux

package dockerx

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// openat2Available is set to false if the running kernel does not support
// openat2 (Linux < 5.6). The first call will detect ENOSYS and disable it.
var openat2Available = true

// secureExtractor holds an open file descriptor to the extraction root
// directory. All extraction operations are performed relative to this fd.
type secureExtractor struct {
	rootFD int    // file descriptor for the extraction root directory
	root   string // absolute path of the extraction root (for proc/fd verification)
}

// newSecureExtractor opens the extraction root directory and returns a
// secureExtractor. The caller must call close() when done.
func newSecureExtractor(rootPath string) (*secureExtractor, error) {
	fd, err := unix.Open(rootPath, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open extraction root %q: %w", rootPath, err)
	}
	return &secureExtractor{rootFD: fd, root: rootPath}, nil
}

// close closes the root file descriptor.
func (se *secureExtractor) close() {
	if se.rootFD >= 0 {
		_ = unix.Close(se.rootFD)
		se.rootFD = -1
	}
}

// secureTraverseDirs opens the directory at relPath relative to startFD.
//
// Security guarantees:
//   - When openat2 is available (Linux 5.6+): RESOLVE_BENEATH ensures the
//     kernel atomically rejects any resolution that would escape the root fd,
//     including concurrent directory-to-symlink swaps (TOCTOU protection).
//     Internal symlinks (relative and absolute-within-root) are followed.
//     If openat2 returns EXDEV for an absolute internal symlink, the fallback
//     verification path is used automatically.
//   - Fallback: component-by-component openat, with /proc/self/fd path
//     verification after each component open. A narrow TOCTOU window exists
//     between sequential opens in this mode. External symlinks are detected
//     and rejected by the verification step.
//
// Returns a file descriptor to the directory. The caller must close it.
// Returns os.ErrNotExist if the path does not exist.
func (se *secureExtractor) secureTraverseDirs(startFD int, relPath string) (int, error) {
	if relPath == "" || relPath == "." {
		dup, err := unix.Dup(startFD)
		if err != nil {
			return -1, fmt.Errorf("dup fd: %w", err)
		}
		return dup, nil
	}

	// Preferred path: openat2 with RESOLVE_BENEATH (Linux 5.6+).
	//
	// RESOLVE_BENEATH: the kernel rejects any path component resolution that
	//   would escape the root fd, atomically, even under concurrent filesystem
	//   changes. Internal symlinks (including absolute ones within root on
	//   compliant kernels) are followed.
	// RESOLVE_NO_MAGICLINKS: prevents /proc/self/fd style magic link escapes.
	if openat2Available {
		fd, err := unix.Openat2(startFD, relPath, &unix.OpenHow{
			Flags:   unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC,
			Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_MAGICLINKS,
		})
		if err == nil {
			return fd, nil
		}
		switch {
		case errors.Is(err, syscall.ENOSYS):
			// openat2 not supported on this kernel; disable and fall through.
			openat2Available = false
		case errors.Is(err, unix.EXDEV):
			// EXDEV from RESOLVE_BENEATH: path escapes root or (on some kernels)
			// absolute internal symlink. Fall through to manual verification path.
			// The manual path correctly handles absolute internal symlinks.
		case errors.Is(err, unix.ELOOP):
			// ELOOP: symlink loop detected — reject.
			return -1, fmt.Errorf("symlink loop detected in path: %w", err)
		case errors.Is(err, syscall.ENOTDIR):
			return -1, fmt.Errorf("path component is not a directory: %w", err)
		case errors.Is(err, syscall.ENOENT):
			return -1, os.ErrNotExist
		default:
			return -1, err
		}
		// Fall through to manual verification for EXDEV and ENOSYS.
	}

	// Fallback: component-by-component traversal with /proc/self/fd verification.
	// Each directory component is opened via openat (which follows symlinks
	// normally). After opening, the fd's canonical path is read from /proc/self/fd
	// and verified to be within the extraction root. This correctly handles both
	// relative and absolute internal symlinks.
	return se.traverseDirsManual(startFD, relPath)
}

// traverseDirsManual traverses relPath component by component from startFD,
// verifying after each step that we have not escaped the root via /proc/self/fd.
func (se *secureExtractor) traverseDirsManual(startFD int, relPath string) (int, error) {
	parts := splitRelPath(relPath)
	currentFD := startFD
	owned := false

	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		// Open the next component. We do NOT use O_NOFOLLOW here because we
		// intentionally allow internal symlinks. The post-open verification step
		// ensures we have not escaped the root.
		nextFD, err := unix.Openat(currentFD, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if owned {
			_ = unix.Close(currentFD)
			owned = false
		}
		if err != nil {
			if errors.Is(err, syscall.ENOENT) {
				return -1, os.ErrNotExist
			}
			if errors.Is(err, syscall.ENOTDIR) {
				return -1, fmt.Errorf("path component %q is not a directory: %w", part, err)
			}
			if errors.Is(err, syscall.ELOOP) {
				return -1, fmt.Errorf("symlink loop at %q: %w", part, err)
			}
			return -1, fmt.Errorf("open directory component %q: %w", part, err)
		}

		// Verify that the opened fd resolves within the extraction root.
		// Reading /proc/self/fd/<n> gives the canonical absolute path of the fd.
		if err := se.verifyFDWithinRoot(nextFD); err != nil {
			_ = unix.Close(nextFD)
			return -1, fmt.Errorf("path escape detected at %q: %w", part, err)
		}

		currentFD = nextFD
		owned = true
	}

	if !owned {
		dup, err := unix.Dup(startFD)
		if err != nil {
			return -1, fmt.Errorf("dup fd: %w", err)
		}
		return dup, nil
	}
	return currentFD, nil
}

// verifyFDWithinRoot checks that fd resolves to a path within se.root by
// reading its canonical path from /proc/self/fd.
func (se *secureExtractor) verifyFDWithinRoot(fd int) error {
	procPath := fmt.Sprintf("/proc/self/fd/%d", fd)
	resolved, err := os.Readlink(procPath)
	if err != nil {
		// If we cannot verify, be conservative and reject.
		return fmt.Errorf("cannot verify fd path: %w", err)
	}
	resolved = filepath.Clean(resolved)
	root := filepath.Clean(se.root)
	if resolved != root && !strings.HasPrefix(resolved, root+string(filepath.Separator)) {
		return fmt.Errorf("resolved path %q is outside extraction root %q", resolved, root)
	}
	return nil
}

// secureOpenOrCreateDir opens the directory component name relative to
// parentFD, creating it (with mode) if it does not exist.
//
// Uses openat2(RESOLVE_BENEATH) when available, falling back to openat with
// /proc/self/fd verification. EXDEV from RESOLVE_BENEATH (absolute internal
// symlinks on conservative kernels) triggers the fallback automatically.
func (se *secureExtractor) secureOpenOrCreateDir(parentFD int, name string, mode os.FileMode) (int, error) {
	// Try to open with openat2 first.
	if openat2Available {
		fd, err := unix.Openat2(parentFD, name, &unix.OpenHow{
			Flags:   unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC,
			Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_MAGICLINKS,
		})
		if err == nil {
			return fd, nil
		}
		switch {
		case errors.Is(err, syscall.ENOSYS):
			openat2Available = false
			// Fall through to openat path.
		case errors.Is(err, unix.EXDEV):
			// Path escapes root or absolute internal symlink (conservative kernel).
			// Fall through to openat+verification path.
		case errors.Is(err, unix.ELOOP):
			return -1, fmt.Errorf("symlink loop at %q", name)
		case errors.Is(err, syscall.ENOENT):
			goto createDir
		case errors.Is(err, syscall.ENOTDIR):
			return -1, fmt.Errorf("path component %q is not a directory: %w", name, err)
		default:
			return -1, fmt.Errorf("open dir %q: %w", name, err)
		}
	}

	// Try opening via openat with post-open /proc/self/fd verification.
	{
		fd, err := unix.Openat(parentFD, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err == nil {
			if verr := se.verifyFDWithinRoot(fd); verr != nil {
				_ = unix.Close(fd)
				return -1, fmt.Errorf("open dir %q escapes root: %w", name, verr)
			}
			return fd, nil
		}
		if !errors.Is(err, syscall.ENOENT) {
			if errors.Is(err, syscall.ENOTDIR) {
				return -1, fmt.Errorf("path component %q is not a directory: %w", name, err)
			}
			if errors.Is(err, syscall.ELOOP) {
				return -1, fmt.Errorf("symlink loop at %q: %w", name, err)
			}
			return -1, fmt.Errorf("open dir %q: %w", name, err)
		}
		// ENOENT: fall through to creation.
	}

createDir:
	// Directory does not exist; create it with mkdirat.
	if err := unix.Mkdirat(parentFD, name, uint32(mode.Perm())); err != nil {
		if !errors.Is(err, syscall.EEXIST) {
			return -1, fmt.Errorf("mkdir %q: %w", name, err)
		}
	}

	// Open the newly created (or race-created) directory.
	if openat2Available {
		fd, err := unix.Openat2(parentFD, name, &unix.OpenHow{
			Flags:   unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC,
			Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_MAGICLINKS,
		})
		if err == nil {
			return fd, nil
		}
		// Fall through to openat on error.
	}

	fd, err := unix.Openat(parentFD, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, fmt.Errorf("open newly created dir %q: %w", name, err)
	}
	if err := se.verifyFDWithinRoot(fd); err != nil {
		_ = unix.Close(fd)
		return -1, fmt.Errorf("newly created dir %q escaped root: %w", name, err)
	}
	return fd, nil
}

// CreateDir creates a directory at relPath (relative to the extraction root),
// creating all intermediate components securely. Each component traversal uses
// openat2(RESOLVE_BENEATH) or verified openat to prevent escape.
func (se *secureExtractor) CreateDir(relPath string, mode os.FileMode) error {
	parts := splitRelPath(relPath)
	if len(parts) == 0 {
		return nil
	}

	currentFD := se.rootFD
	owned := false
	defer func() {
		if owned {
			_ = unix.Close(currentFD)
		}
	}()

	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		nextFD, err := se.secureOpenOrCreateDir(currentFD, part, mode)
		if owned {
			_ = unix.Close(currentFD)
			owned = false
		}
		if err != nil {
			return fmt.Errorf("create dir component %q in %q: %w", part, relPath, err)
		}
		currentFD = nextFD
		owned = true
	}
	return nil
}

// CreateFile creates a regular file at relPath (relative to the extraction
// root) and writes the contents from r.
//
// The parent directories are traversed securely. The final file is created
// with O_NOFOLLOW to prevent following a symlink at the destination.
func (se *secureExtractor) CreateFile(relPath string, mode os.FileMode, r io.Reader) error {
	dir, base := filepath.Split(relPath)
	dir = filepath.Clean(dir)

	parentFD, err := se.secureTraverseDirs(se.rootFD, dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if err2 := se.CreateDir(dir, 0755); err2 != nil {
				return fmt.Errorf("create parent dirs for %q: %w", relPath, err2)
			}
			parentFD, err = se.secureTraverseDirs(se.rootFD, dir)
			if err != nil {
				return fmt.Errorf("re-open parent dir for %q: %w", relPath, err)
			}
		} else {
			return fmt.Errorf("traverse to parent of %q: %w", relPath, err)
		}
	}
	defer unix.Close(parentFD)

	// O_NOFOLLOW ensures the final component is not a symlink.
	// This prevents a concurrent swap of base from a file to a symlink
	// from redirecting the write to an external path.
	fd, err := unix.Openat(parentFD, base,
		unix.O_WRONLY|unix.O_CREAT|unix.O_TRUNC|unix.O_NOFOLLOW|unix.O_CLOEXEC,
		uint32(mode.Perm()))
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return fmt.Errorf("destination %q is a symlink (O_NOFOLLOW rejected)", relPath)
		}
		return fmt.Errorf("create file %q: %w", relPath, err)
	}

	f := os.NewFile(uintptr(fd), relPath)
	defer f.Close()

	if _, err := io.Copy(f, r); err != nil {
		return fmt.Errorf("write file %q: %w", relPath, err)
	}
	return nil
}

// CreateSymlink creates a symlink at relPath pointing to target.
// The parent directory is traversed securely. The symlink is created via
// symlinkat relative to the secured parent fd and is never followed.
func (se *secureExtractor) CreateSymlink(relPath, target string) error {
	dir, base := filepath.Split(relPath)
	dir = filepath.Clean(dir)

	parentFD, err := se.secureTraverseDirs(se.rootFD, dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if err2 := se.CreateDir(dir, 0755); err2 != nil {
				return fmt.Errorf("create parent dirs for symlink %q: %w", relPath, err2)
			}
			parentFD, err = se.secureTraverseDirs(se.rootFD, dir)
			if err != nil {
				return fmt.Errorf("re-open parent dir for symlink %q: %w", relPath, err)
			}
		} else {
			return fmt.Errorf("traverse to parent of symlink %q: %w", relPath, err)
		}
	}
	defer unix.Close(parentFD)

	// symlinkat(target, parentFD, base) creates the symlink relative to parentFD.
	// The created symlink is not followed during this operation.
	if err := unix.Symlinkat(target, parentFD, base); err != nil {
		return fmt.Errorf("create symlink %q -> %q: %w", relPath, target, err)
	}
	return nil
}

// CreateHardlink creates a hardlink at newRelPath pointing to existingRelPath.
// Both paths are resolved via secured fd traversal. The source is opened with
// O_NOFOLLOW to verify it is a regular file (not a symlink), and the fd is
// then used with linkat(AT_EMPTY_PATH) to create the hardlink. This makes the
// stat-then-link sequence atomic — there is no window for a concurrent
// symlink swap between verification and link creation.
func (se *secureExtractor) CreateHardlink(newRelPath, existingRelPath string) error {
	// Resolve source parent securely.
	srcDir, srcBase := filepath.Split(existingRelPath)
	srcDir = filepath.Clean(srcDir)
	srcParentFD, err := se.secureTraverseDirs(se.rootFD, srcDir)
	if err != nil {
		return fmt.Errorf("traverse to hardlink source parent %q: %w", existingRelPath, err)
	}
	defer unix.Close(srcParentFD)

	// Open the source with O_NOFOLLOW. If it is a symlink, ELOOP is returned
	// immediately — no TOCTOU window between checking and linking.
	// Then use linkat(AT_EMPTY_PATH) to create the hardlink from the fd.
	srcFD, err := unix.Openat(srcParentFD, srcBase, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return fmt.Errorf("hardlink source %q is a symlink (O_NOFOLLOW rejected)", existingRelPath)
		}
		return fmt.Errorf("open hardlink source %q: %w", existingRelPath, err)
	}
	defer unix.Close(srcFD)

	// Verify source is a regular file (not a device/special file) via fstat on the fd.
	var stat unix.Stat_t
	if err := unix.Fstat(srcFD, &stat); err != nil {
		return fmt.Errorf("fstat hardlink source %q: %w", existingRelPath, err)
	}
	if stat.Mode&syscall.S_IFMT != syscall.S_IFREG {
		return fmt.Errorf("hardlink source %q is not a regular file (mode %04o)", existingRelPath, stat.Mode)
	}

	// Resolve destination parent securely.
	dstDir, dstBase := filepath.Split(newRelPath)
	dstDir = filepath.Clean(dstDir)
	dstParentFD, err := se.secureTraverseDirs(se.rootFD, dstDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if err2 := se.CreateDir(dstDir, 0755); err2 != nil {
				return fmt.Errorf("create parent dirs for hardlink %q: %w", newRelPath, err2)
			}
			dstParentFD, err = se.secureTraverseDirs(se.rootFD, dstDir)
			if err != nil {
				return fmt.Errorf("re-open parent dir for hardlink %q: %w", newRelPath, err)
			}
		} else {
			return fmt.Errorf("traverse to hardlink dest parent %q: %w", newRelPath, err)
		}
	}
	defer unix.Close(dstParentFD)

	// linkat(srcFD, "", dstParentFD, dstBase, AT_EMPTY_PATH) creates a hardlink
	// to the exact inode referenced by srcFD. Since srcFD was opened with O_NOFOLLOW
	// on a verified regular file, this is race-free: no path-string resolution
	// occurs, and the link target is the fd, not the directory entry.
	//
	// AT_EMPTY_PATH is not supported on all kernels (notably WSL2 returns ESRCH).
	// Fallback: use /proc/self/fd/<n> as the source path with AT_SYMLINK_FOLLOW.
	// /proc/self/fd/N is a magic symlink that always resolves to the fd's inode,
	// which is stable (inode-locked) regardless of directory entry swaps.
	// AT_SYMLINK_FOLLOW follows this magic symlink to the actual file.
	if err := unix.Linkat(srcFD, "", dstParentFD, dstBase, unix.AT_EMPTY_PATH); err != nil {
		// Fallback for kernels without AT_EMPTY_PATH support (e.g., WSL2).
		procPath := fmt.Sprintf("/proc/self/fd/%d", srcFD)
		if err := unix.Linkat(srcParentFD, procPath, dstParentFD, dstBase, unix.AT_SYMLINK_FOLLOW); err != nil {
			return fmt.Errorf("create hardlink %q -> %q: %w", newRelPath, existingRelPath, err)
		}
	}
	return nil
}

// splitRelPath splits a relative path into its directory components.
func splitRelPath(p string) []string {
	p = filepath.ToSlash(filepath.Clean(p))
	if p == "." || p == "" {
		return nil
	}
	parts := strings.Split(p, "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" && part != "." {
			out = append(out, part)
		}
	}
	return out
}

// validateSymlinkTarget checks that a symlink target (as written in the
// archive) does not escape the extraction root when resolved lexically
// relative to the symlink's parent directory.
//
// Rejects:
//   - Relative targets that lexically escape the extraction root
//   - Absolute targets that resolve outside the extraction root
//
// Allows:
//   - Relative targets that stay within the root
//   - Absolute targets that resolve within the root (e.g., /tmp/root/subdir
//     when extractionRoot is /tmp/root)
//
// Note: this is a lexical-only check. The secureExtractor prevents traversal
// through any created symlinks at extraction time via secured fd traversal.
func validateSymlinkTarget(relParentDir, target, extractionRoot string) error {
	if filepath.IsAbs(target) {
		// Absolute target: resolve relative to filesystem root.
		// Check if it resolves within the extraction root.
		absTarget := filepath.Clean(target)
		rel, err := filepath.Rel(extractionRoot, absTarget)
		if err != nil {
			return fmt.Errorf("compute relative target: %w", err)
		}
		if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("absolute symlink target %q escapes extraction root", target)
		}
		return nil
	}
	// Resolve the target relative to the symlink's parent directory within
	// the extraction root.
	absParent := filepath.Join(extractionRoot, relParentDir)
	absTarget := filepath.Join(absParent, target)
	absTarget = filepath.Clean(absTarget)

	rel, err := filepath.Rel(extractionRoot, absTarget)
	if err != nil {
		return fmt.Errorf("compute relative target: %w", err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("symlink target %q escapes extraction root", target)
	}
	return nil
}
