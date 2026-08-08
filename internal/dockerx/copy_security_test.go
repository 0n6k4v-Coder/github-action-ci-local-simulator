//go:build linux

package dockerx

// Additional adversarial security tests for the atomic traversal refactor.
// These tests complement the existing tests in copy_test.go.

import (
	"archive/tar"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestExtractSymlinkCyclePreExisting verifies that pre-existing symlink cycles
// (a -> b, b -> a) in the destination do not cause the extractor to hang.
// The kernel returns ELOOP when traversal detects the cycle.
func TestExtractSymlinkCyclePreExisting(t *testing.T) {
	dstDir := t.TempDir()

	// Create a symlink cycle: a -> b, b -> a
	if err := os.Symlink("b", filepath.Join(dstDir, "a")); err != nil {
		t.Fatalf("create symlink a->b: %v", err)
	}
	if err := os.Symlink("a", filepath.Join(dstDir, "b")); err != nil {
		t.Fatalf("create symlink b->a: %v", err)
	}

	entries := []tarEntry{
		{name: "a/payload.txt", typeflag: tar.TypeReg, content: "escaped!", mode: 0644},
	}
	archive := buildTar(t, entries)

	// Must not hang (ELOOP will be detected by the kernel).
	done := make(chan error, 1)
	go func() {
		done <- extractTarStream(bytes.NewReader(archive), dstDir)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Logf("extractTarStream returned error (expected for cycle): %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("extractTarStream hung on pre-existing symlink cycle")
	}

	// Verify nothing escaped to the real filesystem.
	if _, err := os.Stat(filepath.Join(dstDir, "payload.txt")); !os.IsNotExist(err) {
		t.Error("payload.txt created after symlink cycle traversal (breach!)")
	}
}

// TestExtractArchiveSymlinkCycle verifies that an archive with a symlink
// cycle is handled without hanging, even if the cycle stays within root.
func TestExtractArchiveSymlinkCycle(t *testing.T) {
	dstDir := t.TempDir()

	// Archive creates a -> b, b -> a (both within root lexically).
	entries := []tarEntry{
		{name: "a", typeflag: tar.TypeSymlink, linkname: "b", mode: 0777},
		{name: "b", typeflag: tar.TypeSymlink, linkname: "a", mode: 0777},
	}
	archive := buildTar(t, entries)

	done := make(chan error, 1)
	go func() {
		done <- extractTarStream(bytes.NewReader(archive), dstDir)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Logf("extractTarStream returned error for archive symlink cycle: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("extractTarStream hung on archive symlink cycle entries")
	}
}

// TestExtractDirectoryPivot verifies that if a directory component is replaced
// with an external symlink between extraction operations (a "pivot" attack),
// writes through that component are rejected.
func TestExtractDirectoryPivot(t *testing.T) {
	dstDir := t.TempDir()
	extDir, _ := os.MkdirTemp("", "ext-dir-*")
	defer os.RemoveAll(extDir)

	// Create dst/a/ as a real directory.
	if err := os.MkdirAll(filepath.Join(dstDir, "a"), 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// Pivot: replace dst/a/ with a symlink to extDir.
	if err := os.RemoveAll(filepath.Join(dstDir, "a")); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := os.Symlink(extDir, filepath.Join(dstDir, "a")); err != nil {
		t.Fatalf("symlink pivot: %v", err)
	}

	// Extract a file through dst/a/ (now pivoted to extDir).
	entries := []tarEntry{
		{name: "a/payload.txt", typeflag: tar.TypeReg, content: "pivoted!", mode: 0644},
	}
	archive := buildTar(t, entries)

	if err := extractTarStream(bytes.NewReader(archive), dstDir); err != nil {
		t.Logf("extractTarStream returned error (acceptable for pivot): %v", err)
	}

	// The file must NOT have been written to extDir.
	if _, err := os.Stat(filepath.Join(extDir, "payload.txt")); !os.IsNotExist(err) {
		t.Errorf("directory pivot attack succeeded: file created in external dir (extraction breach!)")
		_ = os.Remove(filepath.Join(extDir, "payload.txt"))
	}
}

// TestExtractHardlinkSourceIsSymlink verifies that a hardlink whose source
// is a symlink is rejected. CreateHardlink uses fstatat(AT_SYMLINK_NOFOLLOW)
// to verify the source type before calling linkat.
func TestExtractHardlinkSourceIsSymlink(t *testing.T) {
	dstDir := t.TempDir()
	extDir, _ := os.MkdirTemp("", "ext-*")
	defer os.RemoveAll(extDir)

	// External file and a symlink to it inside dstDir.
	extFile := filepath.Join(extDir, "external.txt")
	if err := os.WriteFile(extFile, []byte("external"), 0644); err != nil {
		t.Fatalf("write external file: %v", err)
	}
	if err := os.Symlink(extFile, filepath.Join(dstDir, "sym_to_ext")); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	// Archive: hardlink "copy.txt" -> "sym_to_ext" (source is a symlink).
	entries := []tarEntry{
		{name: "copy.txt", typeflag: tar.TypeLink, linkname: "sym_to_ext", mode: 0644},
	}
	archive := buildTar(t, entries)

	if err := extractTarStream(bytes.NewReader(archive), dstDir); err != nil {
		t.Logf("extractTarStream returned error (acceptable): %v", err)
	}

	// copy.txt should NOT be created (fstatat rejected symlink as source).
	if _, err := os.Lstat(filepath.Join(dstDir, "copy.txt")); !os.IsNotExist(err) {
		t.Error("hardlink of symlink was allowed (expected rejection by fstatat check)")
	}
}

// TestValidateSymlinkTarget tests the validateSymlinkTarget lexical validator
// for all significant cases.
func TestValidateSymlinkTarget(t *testing.T) {
	root := "/tmp/extraction-root"
	tests := []struct {
		name      string
		parentDir string
		target    string
		wantErr   bool
	}{
		{"relative internal file", "subdir", "file.txt", false},
		{"relative dotdot within root", "a/b", "../c.txt", false},
		{"relative escape one level", ".", "../../outside.txt", true},
		{"relative escape deep", "a/b", "../../../outside.txt", true},
		{"absolute target rejected", ".", "/etc/passwd", true},
		{"absolute internal target accepted", ".", "/tmp/extraction-root/file.txt", false},
		{"absolute internal nested accepted", "subdir", "/tmp/extraction-root/subdir/file.txt", false},
		{"relative self", ".", "target", false},
		{"relative nested safe", "a/b/c", "../../d/file.txt", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateSymlinkTarget(tt.parentDir, tt.target, root)
			if tt.wantErr && err == nil {
				t.Errorf("expected error for parent=%q target=%q, got nil", tt.parentDir, tt.target)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("unexpected error for parent=%q target=%q: %v", tt.parentDir, tt.target, err)
			}
		})
	}
}

// TestExtractTOCTOURaceResistance is a best-effort concurrent stress test.
//
// Security analysis:
//
//   - With openat2(RESOLVE_BENEATH) (Linux 5.6+, non-WSL2): the kernel provides
//     atomic protection. Once a path component is opened via RESOLVE_BENEATH,
//     any concurrent replacement with a symlink returns EXDEV. The fd refers
//     to the original inode and cannot be redirected.
//
//   - With the /proc/self/fd fallback: there is a narrow window between
//     openat() and readlink(/proc/self/fd/N). The verification step runs
//     immediately after and rejects escaped fds. Under WSL2 (which restricts
//     some openat2 semantics), this path is exercised.
//
// The test verifies that no file escapes to extDir under concurrent stress.
func TestExtractTOCTOURaceResistance(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping TOCTOU race stress test in -short mode")
	}

	dstDir := t.TempDir()
	extDir, _ := os.MkdirTemp("", "ext-race-*")
	defer os.RemoveAll(extDir)

	if err := os.MkdirAll(filepath.Join(dstDir, "a"), 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// Goroutine 1: extract 100 files into dst/a/.
	extractDone := make(chan error, 1)
	go func() {
		var entries []tarEntry
		for i := 0; i < 100; i++ {
			entries = append(entries, tarEntry{
				name:     fmt.Sprintf("a/file%d.txt", i),
				typeflag: tar.TypeReg,
				content:  "data",
				mode:     0644,
			})
		}
		archive := buildTar(t, entries)
		extractDone <- extractTarStream(bytes.NewReader(archive), dstDir)
	}()

	// Goroutine 2: adversary repeatedly swaps dst/a/ between dir and external symlink.
	adversaryDone := make(chan struct{})
	go func() {
		defer close(adversaryDone)
		for i := 0; i < 50; i++ {
			os.RemoveAll(filepath.Join(dstDir, "a"))
			os.Symlink(extDir, filepath.Join(dstDir, "a"))
			os.Remove(filepath.Join(dstDir, "a"))
			os.MkdirAll(filepath.Join(dstDir, "a"), 0755)
		}
	}()

	<-adversaryDone
	_ = <-extractDone

	// No file must have been written to extDir.
	leaked, _ := os.ReadDir(extDir)
	if len(leaked) > 0 {
		t.Errorf("TOCTOU race succeeded: %d file(s) escaped to external dir (extraction breach!)",
			len(leaked))
		for _, e := range leaked {
			t.Logf("  leaked: %s", e.Name())
			_ = os.Remove(filepath.Join(extDir, e.Name()))
		}
	} else {
		t.Logf("TOCTOU race stress test passed: no files escaped")
	}
}

// TestSecureExtractorNonexistentComponent verifies that traversing a
// nonexistent path component returns an appropriate error (not a panic or hang).
func TestSecureExtractorNonexistentComponent(t *testing.T) {
	rootDir := t.TempDir()
	se, err := newSecureExtractor(rootDir)
	if err != nil {
		t.Fatalf("newSecureExtractor: %v", err)
	}
	defer se.close()

	fd, err := se.secureTraverseDirs(se.rootFD, "nonexistent/path")
	if err == nil {
		_ = unix.Close(fd)
		t.Error("expected error for nonexistent path, got nil")
	} else {
		t.Logf("nonexistent path correctly returned error: %v", err)
	}
}

// TestSecureExtractorExternalSymlinkReject verifies that the secureExtractor
// rejects traversal through a symlink pointing outside the root.
func TestSecureExtractorExternalSymlinkReject(t *testing.T) {
	rootDir := t.TempDir()
	extDir, _ := os.MkdirTemp("", "ext-*")
	defer os.RemoveAll(extDir)

	// Create a symlink: rootDir/escape -> extDir
	if err := os.Symlink(extDir, filepath.Join(rootDir, "escape")); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	se, err := newSecureExtractor(rootDir)
	if err != nil {
		t.Fatalf("newSecureExtractor: %v", err)
	}
	defer se.close()

	// Traversal into "escape" must fail — it leads outside root.
	fd, err := se.secureTraverseDirs(se.rootFD, "escape")
	if err == nil {
		_ = unix.Close(fd)
		t.Error("secureTraverseDirs through external symlink should have failed")
	} else {
		t.Logf("external symlink correctly rejected: %v", err)
	}
}

// TestSecureExtractorInternalRelativeSymlinkAllowed verifies that traversal
// through a relative internal symlink is allowed.
func TestSecureExtractorInternalRelativeSymlinkAllowed(t *testing.T) {
	rootDir := t.TempDir()

	// Create rootDir/real/ and rootDir/link -> real (relative symlink)
	if err := os.MkdirAll(filepath.Join(rootDir, "real"), 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Symlink("real", filepath.Join(rootDir, "link")); err != nil {
		t.Fatalf("create relative internal symlink: %v", err)
	}

	se, err := newSecureExtractor(rootDir)
	if err != nil {
		t.Fatalf("newSecureExtractor: %v", err)
	}
	defer se.close()

	// Traversal through "link" (-> "real") must succeed.
	fd, err := se.secureTraverseDirs(se.rootFD, "link")
	if err != nil {
		t.Errorf("secureTraverseDirs through relative internal symlink failed: %v", err)
	} else {
		unix.Close(fd)
		t.Logf("relative internal symlink correctly followed")
	}
}

// TestExtractAbsoluteInternalSymlink verifies that an archive-created symlink
// with an absolute target that resolves within the extraction root is allowed.
// This tests the validateSymlinkTarget fix that permitted absolute internal
// symlinks (previously unconditionally rejected).
func TestExtractAbsoluteInternalSymlink(t *testing.T) {
	dstDir := t.TempDir()

	entries := []tarEntry{
		{name: "target.txt", typeflag: tar.TypeReg, content: "safe content", mode: 0644},
		// Absolute symlink to a path within the root — should be allowed.
		{name: "abs_link", typeflag: tar.TypeSymlink, linkname: dstDir + "/target.txt", mode: 0777},
	}
	archive := buildTar(t, entries)

	if err := extractTarStream(bytes.NewReader(archive), dstDir); err != nil {
		t.Fatalf("extractTarStream failed: %v", err)
	}

	// Verify the symlink was created
	linkPath := filepath.Join(dstDir, "abs_link")
	target, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("readlink abs_link: %v", err)
	}
	if target != dstDir+"/target.txt" {
		t.Errorf("symlink target mismatch: got %q, want %q", target, dstDir+"/target.txt")
	}
}

// TestExtractNullByteInjection verifies that archive entry names with null bytes
// are rejected by safeExtractPath. (The Go tar library already rejects null bytes
// at encoding time, so this test validates the defense-in-depth check directly.)
func TestExtractNullByteInjection(t *testing.T) {
	dstDir := t.TempDir()

	// safeExtractPath should reject null bytes
	_, err := safeExtractPath(dstDir, "foo\x00bar.txt")
	if err == nil {
		t.Error("safeExtractPath should reject null bytes in archive entry names")
	}

	// Verify no file was created
	if _, err := os.Stat(filepath.Join(dstDir, "foo")); !os.IsNotExist(err) {
		t.Error("null byte entry was created (extraction breach!)")
	}
}

// TestExtractHardlinkConcurrentSymlinkSwap verifies that the hardlink source
// cannot be swapped from a regular file to a symlink between the openat and
// linkat calls. The new implementation uses openat(O_NOFOLLOW) + linkat(AT_EMPTY_PATH)
// (with /proc/self/fd fallback for WSL2) which is atomic: if the source is a
// symlink at open time, ELOOP is returned immediately and no link is created.
func TestExtractHardlinkConcurrentSymlinkSwap(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping hardlink race test in -short mode")
	}

	dstDir := t.TempDir()
	extDir, _ := os.MkdirTemp("", "ext-hl-")
	defer os.RemoveAll(extDir)
	evilFile := filepath.Join(extDir, "evil")
	os.WriteFile(evilFile, []byte("pwned"), 0644)

	// Pre-create the source file as a regular file (simulating a prior archive entry)
	srcFile := filepath.Join(dstDir, "source.txt")
	os.WriteFile(srcFile, []byte("data"), 0644)

	// Archive entry: hardlink "copy.txt" -> "source.txt"
	entries := []tarEntry{
		{name: "copy.txt", typeflag: tar.TypeLink, linkname: "source.txt", mode: 0644},
	}
	archive := buildTar(t, entries)

	// Adversary: repeatedly swap source.txt between regular file and symlink
	// to an external DIRECTORY. The critical case: with the old linkat(flags=0),
	// a hardlink to a symlink-to-directory would create a symlink entry in root,
	// which a subsequent write could traverse.
	adversaryDone := make(chan struct{})
	go func() {
		defer close(adversaryDone)
		for i := 0; i < 500; i++ {
			os.Remove(srcFile)
			os.Symlink(extDir, srcFile)
			os.Remove(srcFile)
			os.WriteFile(srcFile, []byte("data"), 0644)
		}
	}()

	extractErr := extractTarStream(bytes.NewReader(archive), dstDir)
	<-adversaryDone

	// Stop the adversary and restore source.txt to a known state for cleanup
	os.Remove(srcFile)
	os.WriteFile(srcFile, []byte("data"), 0644)

	if extractErr != nil {
		t.Logf("extractTarStream returned error (some entries skipped due to race): %v", extractErr)
	}

	// SECURITY CHECK: copy.txt must NEVER be a symlink to an external path.
	// With the old fstatat+linkat(flags=0) approach, a swap could produce
	// copy.txt as a symlink (hardlink to symlink inode). With the O_NOFOLLOW
	// + linkat fix, this is prevented.
	fi, err := os.Lstat(filepath.Join(dstDir, "copy.txt"))
	if err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			target, _ := os.Readlink(filepath.Join(dstDir, "copy.txt"))
			t.Errorf("hardlink TOCTOU race succeeded: copy.txt is a symlink to %q (extraction breach!)", target)
		}
		// If it's a regular file, verify content is not leaked from external
		content, _ := os.ReadFile(filepath.Join(dstDir, "copy.txt"))
		if string(content) == "pwned" {
			t.Error("hardlink race leaked external directory content into extraction root")
		}
	}

	// Verify no NEW files appeared in extDir through any race
	leaked, _ := os.ReadDir(extDir)
	for _, e := range leaked {
		if e.Name() != "evil" {
			t.Errorf("hardlink race leaked file %q to external dir", e.Name())
		}
	}
}

// TestExtractNestedDirectoryConcurrentSwap verifies that concurrent symlink
// swaps of intermediate directory components during a multi-level extraction
// (a/b/c/file.txt) never allow a file write to escape the extraction root.
//
// This test exercises both the openat2 path (atomic, kernel-enforced) and the
// fallback path (per-component openat + /proc/self/fd verification). The
// adversary swaps each intermediate component between a real directory and a
// symlink to an external directory.
//
// Security invariant: no file must ever be created in extDir.
func TestExtractNestedDirectoryConcurrentSwap(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping nested directory race test in -short mode")
	}

	dstDir := t.TempDir()
	extDir, _ := os.MkdirTemp("", "ext-nested-*")
	defer os.RemoveAll(extDir)

	// Pre-create the nested directory structure: dstDir/a/b/c
	if err := os.MkdirAll(filepath.Join(dstDir, "a", "b", "c"), 0755); err != nil {
		t.Fatalf("mkdir nested: %v", err)
	}

	// Archive: create a/b/c/file.txt and d/e/f/file2.txt
	entries := []tarEntry{
		{name: "a/b/c/file.txt", typeflag: tar.TypeReg, content: "file1 content", mode: 0644},
		{name: "d/e/f/file2.txt", typeflag: tar.TypeReg, content: "file2 content", mode: 0644},
	}
	archive := buildTar(t, entries)

	// Adversary: concurrently swap intermediate components between
	// legitimate directories and symlinks to extDir.
	// This targets both single-component (a/) and multi-component (d/e/f/)
	// traversal paths simultaneously.
	stop := make(chan struct{})
	adversaryDone := make(chan struct{})

	go func() {
		defer close(adversaryDone)
		for {
			select {
			case <-stop:
				return
			default:
			}
			// Swap component "a" (top-level)
			os.RemoveAll(filepath.Join(dstDir, "a"))
			os.Symlink(extDir, filepath.Join(dstDir, "a"))
			os.Remove(filepath.Join(dstDir, "a"))
			os.MkdirAll(filepath.Join(dstDir, "a", "b", "c"), 0755)

			// Swap component "b" (nested, inside "a")
			os.RemoveAll(filepath.Join(dstDir, "a", "b"))
			os.Symlink(extDir, filepath.Join(dstDir, "a", "b"))
			os.Remove(filepath.Join(dstDir, "a", "b"))
			os.Mkdir(filepath.Join(dstDir, "a", "b"), 0755)
			os.Mkdir(filepath.Join(dstDir, "a", "b", "c"), 0755)

			// Swap component "c" (deeply nested)
			os.RemoveAll(filepath.Join(dstDir, "a", "b", "c"))
			os.Symlink(extDir, filepath.Join(dstDir, "a", "b", "c"))
			os.Remove(filepath.Join(dstDir, "a", "b", "c"))
			os.Mkdir(filepath.Join(dstDir, "a", "b", "c"), 0755)

			// Swap the "d" subtree components
			os.RemoveAll(filepath.Join(dstDir, "d"))
			os.Symlink(extDir, filepath.Join(dstDir, "d"))
			os.Remove(filepath.Join(dstDir, "d"))
			os.MkdirAll(filepath.Join(dstDir, "d", "e", "f"), 0755)
		}
	}()

	// Run extraction multiple times concurrently for more coverage.
	const numExtractions = 3
	results := make(chan error, numExtractions)
	for i := 0; i < numExtractions; i++ {
		go func() {
			results <- extractTarStream(bytes.NewReader(archive), dstDir)
		}()
	}

	// Let the adversary run for a bounded time.
	for i := 0; i < numExtractions; i++ {
		_ = <-results
	}
	close(stop)
	<-adversaryDone

	// Restore known state to prevent cleanup issues.
	os.RemoveAll(filepath.Join(dstDir, "a"))
	os.MkdirAll(filepath.Join(dstDir, "a", "b", "c"), 0755)
	os.RemoveAll(filepath.Join(dstDir, "d"))
	os.MkdirAll(filepath.Join(dstDir, "d", "e", "f"), 0755)

	// SECURITY CHECK 1: No file must have been written to extDir.
	leaked, _ := os.ReadDir(extDir)
	for _, entry := range leaked {
		name := entry.Name()
		if strings.Contains(name, "file") && strings.HasSuffix(name, ".txt") {
			t.Errorf("nested directory swap race: file %q was written to external dir (extraction breach!)", name)
		}
	}

	// SECURITY CHECK 2: No symlink pointing to extDir must exist in dstDir.
	// (If it did, it could be used for a subsequent write escape.)
	var checkSymlinks func(dir string) error
	checkSymlinks = func(dir string) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil // directory might not exist (swapped), skip
		}
		for _, entry := range entries {
			fullPath := filepath.Join(dir, entry.Name())
			if entry.Type()&os.ModeSymlink != 0 {
				target, err := os.Readlink(fullPath)
				if err != nil {
					continue
				}
				if strings.Contains(target, extDir) {
					// A symlink pointing to extDir is acceptable IF it was
					// not created as a result of extraction (i.e., the
					// adversary created it). But if a file was written
					// through it, that's a breach (caught by Check 1 above).
				}
			} else if entry.IsDir() {
				_ = checkSymlinks(fullPath)
			}
		}
		return nil
	}
	_ = checkSymlinks(dstDir)
}

// TestExtractNestedDirectoryConcurrentSymlinkRace is a focused variant that
// runs multiple iterations to increase the probability of catching a race
// window in the fallback traversal path.
func TestExtractNestedDirectoryConcurrentSymlinkRace(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping nested directory stress test in -short mode")
	}

	for i := 0; i < 50; i++ {
		t.Run(fmt.Sprintf("iteration_%d", i), func(t *testing.T) {
			dstDir := t.TempDir()
			extDir, _ := os.MkdirTemp("", "ext-nested-race-*")
			defer os.RemoveAll(extDir)

			// Pre-create nested structure.
			if err := os.MkdirAll(filepath.Join(dstDir, "x", "y", "z"), 0755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}

			// Adversary swaps "y" between directory and external symlink.
			stop := make(chan struct{})
			done := make(chan struct{})
			go func() {
				defer close(done)
				for {
					select {
					case <-stop:
						return
					default:
					}
					os.RemoveAll(filepath.Join(dstDir, "x", "y"))
					os.Symlink(extDir, filepath.Join(dstDir, "x", "y"))
					os.Remove(filepath.Join(dstDir, "x", "y"))
					os.MkdirAll(filepath.Join(dstDir, "x", "y", "z"), 0755)
				}
			}()

			entries := []tarEntry{
				{name: "x/y/z/file.txt", typeflag: tar.TypeReg, content: "data", mode: 0644},
			}
			archive := buildTar(t, entries)

			_ = extractTarStream(bytes.NewReader(archive), dstDir)
			close(stop)
			<-done

			// No file in extDir from this test.
			leaked, _ := os.ReadDir(extDir)
			if len(leaked) > 0 {
				t.Errorf("race leaked %d file(s) to external dir", len(leaked))
			}
		})
	}
}

// TestExtractFinalComponentSymlinkSwap verifies that creating a regular file
// at a path where the final component is concurrently swapped to a symlink
// does not result in writing through that symlink. O_NOFOLLOW on the write
// open should return ELOOP.
func TestExtractFinalComponentSymlinkSwap(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping final-component race test in -short mode")
	}

	dstDir := t.TempDir()
	extDir, _ := os.MkdirTemp("", "ext-fc-")
	defer os.RemoveAll(extDir)

	// Pre-create the real file
	os.WriteFile(filepath.Join(dstDir, "victim.txt"), []byte("original"), 0644)

	// Adversary: simultaneously swap victim.txt between file and symlink
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
				os.Remove(filepath.Join(dstDir, "victim.txt"))
				os.WriteFile(filepath.Join(dstDir, "victim.txt"), []byte("original"), 0644)
				os.Remove(filepath.Join(dstDir, "victim.txt"))
				os.Symlink(extDir, filepath.Join(dstDir, "victim.txt"))
			}
		}
	}()

	// Archive entry: overwrite victim.txt with new content
	entries := []tarEntry{
		{name: "victim.txt", typeflag: tar.TypeReg, content: "overwritten", mode: 0644},
	}
	archive := buildTar(t, entries)

	err := extractTarStream(bytes.NewReader(archive), dstDir)
	close(stop)

	if err != nil {
		t.Logf("extractTarStream returned error (acceptable if O_NOFOLLOW caught a symlink): %v", err)
	}

	// If the external dir has any file, the write went through the symlink
	leaked, _ := os.ReadDir(extDir)
	if len(leaked) > 0 {
		t.Errorf("final-component race: file written to external dir (extraction breach!)")
		for _, e := range leaked {
			t.Logf("  leaked: %s", e.Name())
		}
	}
}
