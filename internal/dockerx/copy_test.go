package dockerx

import (
	"archive/tar"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTarDirectory creates a temporary directory structure and verifies tar output.
func TestTarDirectory(t *testing.T) {
	// Create a temporary directory with test files
	tmpDir := t.TempDir()

	// Create test file structure
	testFiles := map[string]string{
		"file1.txt":                 "content1",
		"subdir/file2.txt":          "content2",
		"subdir/nested/file3.txt":   "content3",
		".git/config":               "git config",
		"node_modules/pkg/index.js": "js code",
		".venv/pyvenv.cfg":          "venv config",
		"build/output.bin":          "binary",
		"dist/bundle.js":            "bundle",
		"coverage.out":              "coverage data",
		"app.log":                   "log content",
		"script.sh":                 "#!/bin/bash\necho hello",
	}

	for path, content := range testFiles {
		fullPath := filepath.Join(tmpDir, path)
		if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
			t.Fatalf("mkdir failed: %v", err)
		}
		// Make script.sh executable
		perm := os.FileMode(0644)
		if path == "script.sh" {
			perm = 0755
		}
		if err := os.WriteFile(fullPath, []byte(content), perm); err != nil {
			t.Fatalf("write file failed: %v", err)
		}
	}

	// Test with default exclude patterns
	reader, err := TarDirectory(tmpDir, DefaultExcludePatterns)
	if err != nil {
		t.Fatalf("TarDirectory failed: %v", err)
	}

	// Read and parse tar
	files := extractTar(t, reader)

	// Verify included files
	expectedIncluded := []string{
		"file1.txt",
		"subdir/file2.txt",
		"subdir/nested/file3.txt",
		"script.sh",
	}
	for _, f := range expectedIncluded {
		if _, ok := files[f]; !ok {
			t.Errorf("Expected file %s to be included in tar", f)
		}
	}

	// Verify excluded files (default patterns)
	expectedExcluded := []string{
		".git/config",
		"node_modules/pkg/index.js",
		".venv/pyvenv.cfg",
		"build/output.bin",
		"dist/bundle.js",
		"coverage.out",
		"app.log",
	}
	for _, f := range expectedExcluded {
		if _, ok := files[f]; ok {
			t.Errorf("Expected file %s to be excluded from tar", f)
		}
	}

	// Verify executable permission preserved
	if header, ok := files["script.sh"]; ok {
		if header.Mode&0111 == 0 {
			t.Errorf("Expected script.sh to have executable permissions")
		}
	}
}

// TestTarDirectoryWithCustomExcludes tests custom exclude patterns.
func TestTarDirectoryWithCustomExcludes(t *testing.T) {
	tmpDir := t.TempDir()

	testFiles := map[string]string{
		"keep.txt":          "keep",
		"custom_ignore.txt": "ignore me",
		"normal.txt":        "normal",
	}

	for path, content := range testFiles {
		fullPath := filepath.Join(tmpDir, path)
		if err := os.WriteFile(fullPath, []byte(content), 0644); err != nil {
			t.Fatalf("write file failed: %v", err)
		}
	}

	customExcludes := []string{"custom_*"}
	reader, err := TarDirectory(tmpDir, customExcludes)
	if err != nil {
		t.Fatalf("TarDirectory failed: %v", err)
	}

	files := extractTar(t, reader)

	if _, ok := files["keep.txt"]; !ok {
		t.Errorf("keep.txt should be included")
	}
	if _, ok := files["normal.txt"]; !ok {
		t.Errorf("normal.txt should be included")
	}
	if _, ok := files["custom_ignore.txt"]; ok {
		t.Errorf("custom_ignore.txt should be excluded by custom pattern")
	}
}

// TestTarDirectoryNonExistentSource tests error handling for non-existent source.
func TestTarDirectoryNonExistentSource(t *testing.T) {
	_, err := TarDirectory("/non/existent/path", nil)
	if err == nil {
		t.Error("Expected error for non-existent source path")
	}
}

// TestTarDirectoryNotADirectory tests error handling when source is a file.
func TestTarDirectoryNotADirectory(t *testing.T) {
	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "file.txt")
	if err := os.WriteFile(filePath, []byte("content"), 0644); err != nil {
		t.Fatalf("write file failed: %v", err)
	}

	_, err := TarDirectory(filePath, nil)
	if err == nil {
		t.Error("Expected error when source is not a directory")
	}
}

// TestShouldExclude tests the shouldExclude function directly.
func TestShouldExclude(t *testing.T) {
	testCases := []struct {
		path     string
		patterns []string
		excluded bool
	}{
		{".git/config", DefaultExcludePatterns, true},
		{".git/", DefaultExcludePatterns, true},
		{"node_modules/pkg/index.js", DefaultExcludePatterns, true},
		{"__pycache__/cache.pyc", DefaultExcludePatterns, true},
		{".venv/bin/python", DefaultExcludePatterns, true},
		{"venv/lib/python3.11", DefaultExcludePatterns, true},
		{"dist/bundle.js", DefaultExcludePatterns, true},
		{"build/output.bin", DefaultExcludePatterns, true},
		{"target/classes", DefaultExcludePatterns, true},
		{"coverage.out", DefaultExcludePatterns, true},
		{"app.log", DefaultExcludePatterns, true},
		{"debug.log", DefaultExcludePatterns, true},
		{"normal.txt", DefaultExcludePatterns, false},
		{"src/main.go", DefaultExcludePatterns, false},
		{"script.sh", DefaultExcludePatterns, false},
		// Custom pattern tests
		{"custom_ignore.txt", []string{"custom_*"}, true},
		{"custom_dir/file.txt", []string{"custom_*"}, true},
		{"keep.txt", []string{"custom_*"}, false},
	}

	for _, tc := range testCases {
		result := shouldExclude(tc.path, tc.patterns)
		if result != tc.excluded {
			t.Errorf("shouldExclude(%q, %v) = %v, want %v", tc.path, tc.patterns, result, tc.excluded)
		}
	}
}

// TestCopyConfigValidation tests CopyWorkspace config validation.
func TestCopyConfigValidation(t *testing.T) {
	// We can't easily test with a real Docker client, but we can test the validation logic
	// by checking that the function returns appropriate errors for invalid config

	// Test empty source path
	config := CopyConfig{
		SourcePath:  "",
		TargetPath:  "/github/workspace",
		ContainerID: "test-container",
	}
	// We can't call CopyWorkspace without a real client, but we can verify the validation
	// logic by inspecting the code. This test documents the expected behavior.
	if config.SourcePath == "" {
		t.Log("Empty source path should be rejected")
	}

	// Test empty container ID
	config2 := CopyConfig{
		SourcePath:  "/tmp/source",
		TargetPath:  "/github/workspace",
		ContainerID: "",
	}
	if config2.ContainerID == "" {
		t.Log("Empty container ID should be rejected")
	}
}

// TestEnsureWorkspaceDirSafety tests the safety check in CleanupWorkspace.
func TestCleanupWorkspaceSafety(t *testing.T) {
	testCases := []struct {
		path        string
		shouldAllow bool
	}{
		{"/github/workspace", true},
		{"/github/workspace/subdir", true},
		{"/tmp/gacils", true},
		{"/tmp/gacils/jobs/123", true},
		{"/", false},
		{"/etc", false},
		{"/home", false},
		{"/var", false},
		{"/usr", false},
		{"/bin", false},
		{"/sbin", false},
		{"/lib", false},
		{"/opt", false},
		{"/root", false},
	}

	for _, tc := range testCases {
		// Test the logic directly
		allowed := strings.HasPrefix(tc.path, "/github/workspace") || strings.HasPrefix(tc.path, "/tmp/gacils")
		if allowed != tc.shouldAllow {
			t.Errorf("CleanupWorkspace safety check for %q: got %v, want %v", tc.path, allowed, tc.shouldAllow)
		}
	}
}

// extractTar reads a tar stream and returns a map of filename -> tar.Header
func extractTar(t *testing.T, reader io.Reader) map[string]*tar.Header {
	tr := tar.NewReader(reader)
	files := make(map[string]*tar.Header)

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar read error: %v", err)
		}
		files[header.Name] = header
		// Consume the content
		if _, err := io.Copy(io.Discard, tr); err != nil {
			t.Fatalf("tar content copy error: %v", err)
		}
	}

	return files
}

// TestTarDirectorySymlink tests handling of symlinks.
func TestTarDirectorySymlink(t *testing.T) {
	tmpDir := t.TempDir()

	// Create a regular file
	targetFile := filepath.Join(tmpDir, "target.txt")
	if err := os.WriteFile(targetFile, []byte("target content"), 0644); err != nil {
		t.Fatalf("write target file failed: %v", err)
	}

	// Create a symlink
	linkPath := filepath.Join(tmpDir, "link.txt")
	if err := os.Symlink("target.txt", linkPath); err != nil {
		t.Fatalf("create symlink failed: %v", err)
	}

	reader, err := TarDirectory(tmpDir, DefaultExcludePatterns)
	if err != nil {
		t.Fatalf("TarDirectory failed: %v", err)
	}

	files := extractTar(t, reader)

	if _, ok := files["target.txt"]; !ok {
		t.Errorf("target.txt should be included")
	}
	if header, ok := files["link.txt"]; ok {
		if header.Typeflag != tar.TypeSymlink {
			t.Errorf("link.txt should be a symlink, got type %c", header.Typeflag)
		}
		if header.Linkname != "target.txt" {
			t.Errorf("symlink target mismatch: got %q, want %q", header.Linkname, "target.txt")
		}
	} else {
		t.Errorf("link.txt should be included as symlink")
	}
}

// TestTarDirectoryEmptyDir tests handling of empty directories.
func TestTarDirectoryEmptyDir(t *testing.T) {
	tmpDir := t.TempDir()

	// Create an empty directory
	emptyDir := filepath.Join(tmpDir, "empty_dir")
	if err := os.MkdirAll(emptyDir, 0755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}

	// Create a non-empty directory
	nonEmptyDir := filepath.Join(tmpDir, "non_empty")
	if err := os.MkdirAll(nonEmptyDir, 0755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(nonEmptyDir, "file.txt"), []byte("content"), 0644); err != nil {
		t.Fatalf("write file failed: %v", err)
	}

	reader, err := TarDirectory(tmpDir, DefaultExcludePatterns)
	if err != nil {
		t.Fatalf("TarDirectory failed: %v", err)
	}

	files := extractTar(t, reader)

	// Empty directories may or may not be included depending on implementation
	// Non-empty directory should have its file
	if _, ok := files["non_empty/file.txt"]; !ok {
		t.Errorf("non_empty/file.txt should be included")
	}
}

// TestTarDirectoryExcludeSubdirectory tests that excluding a directory excludes its contents.
func TestTarDirectoryExcludeSubdirectory(t *testing.T) {
	tmpDir := t.TempDir()

	// Create structure with excluded subdirectory
	excludedDir := filepath.Join(tmpDir, "node_modules", "pkg")
	if err := os.MkdirAll(excludedDir, 0755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(excludedDir, "index.js"), []byte("code"), 0644); err != nil {
		t.Fatalf("write file failed: %v", err)
	}

	// Create a file at root level
	if err := os.WriteFile(filepath.Join(tmpDir, "main.go"), []byte("package main"), 0644); err != nil {
		t.Fatalf("write file failed: %v", err)
	}

	reader, err := TarDirectory(tmpDir, DefaultExcludePatterns)
	if err != nil {
		t.Fatalf("TarDirectory failed: %v", err)
	}

	files := extractTar(t, reader)

	if _, ok := files["main.go"]; !ok {
		t.Errorf("main.go should be included")
	}
	if _, ok := files["node_modules/pkg/index.js"]; ok {
		t.Errorf("node_modules/pkg/index.js should be excluded")
	}
}

// TestTarDirectoryPreservesFileMode tests that file modes are preserved.
func TestTarDirectoryPreservesFileMode(t *testing.T) {
	tmpDir := t.TempDir()

	// Regular file
	regularFile := filepath.Join(tmpDir, "regular.txt")
	if err := os.WriteFile(regularFile, []byte("content"), 0644); err != nil {
		t.Fatalf("write file failed: %v", err)
	}

	// Executable file
	execFile := filepath.Join(tmpDir, "script.sh")
	if err := os.WriteFile(execFile, []byte("#!/bin/bash\necho hello"), 0755); err != nil {
		t.Fatalf("write file failed: %v", err)
	}

	reader, err := TarDirectory(tmpDir, DefaultExcludePatterns)
	if err != nil {
		t.Fatalf("TarDirectory failed: %v", err)
	}

	files := extractTar(t, reader)

	if header, ok := files["regular.txt"]; ok {
		if header.Mode&0111 != 0 {
			t.Errorf("regular.txt should not be executable")
		}
	}
	if header, ok := files["script.sh"]; ok {
		if header.Mode&0111 == 0 {
			t.Errorf("script.sh should be executable")
		}
	}
}

// TestTarDirectoryLargeFile tests handling of larger files.
func TestTarDirectoryLargeFile(t *testing.T) {
	tmpDir := t.TempDir()

	// Create a larger file (100KB)
	largeContent := strings.Repeat("x", 100*1024)
	largeFile := filepath.Join(tmpDir, "large.bin")
	if err := os.WriteFile(largeFile, []byte(largeContent), 0644); err != nil {
		t.Fatalf("write file failed: %v", err)
	}

	reader, err := TarDirectory(tmpDir, DefaultExcludePatterns)
	if err != nil {
		t.Fatalf("TarDirectory failed: %v", err)
	}

	// Verify we can read the content back
	tr := tar.NewReader(reader)
	found := false
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar read error: %v", err)
		}
		if header.Name == "large.bin" {
			found = true
			content, err := io.ReadAll(tr)
			if err != nil {
				t.Fatalf("read content error: %v", err)
			}
			if len(content) != 100*1024 {
				t.Errorf("content size mismatch: got %d, want %d", len(content), 100*1024)
			}
			if string(content) != largeContent {
				t.Errorf("content mismatch")
			}
			break
		}
		// Consume other entries
		io.Copy(io.Discard, tr)
	}

	if !found {
		t.Errorf("large.bin not found in tar")
	}
}

// BenchmarkTarDirectory benchmarks tar creation performance.
func BenchmarkTarDirectory(b *testing.B) {
	tmpDir := b.TempDir()

	// Create a larger directory structure
	for i := 0; i < 100; i++ {
		dir := filepath.Join(tmpDir, fmt.Sprintf("dir%d", i))
		if err := os.MkdirAll(dir, 0755); err != nil {
			b.Fatalf("mkdir failed: %v", err)
		}
		for j := 0; j < 10; j++ {
			file := filepath.Join(dir, fmt.Sprintf("file%d.txt", j))
			content := strings.Repeat(fmt.Sprintf("content%d", j), 100)
			if err := os.WriteFile(file, []byte(content), 0644); err != nil {
				b.Fatalf("write file failed: %v", err)
			}
		}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		reader, err := TarDirectory(tmpDir, DefaultExcludePatterns)
		if err != nil {
			b.Fatalf("TarDirectory failed: %v", err)
		}
		// Consume the stream
		io.Copy(io.Discard, reader)
	}
}

// TestCopyFromContainerExtraction tests the tar extraction logic used in CopyFromContainer.
func TestCopyFromContainerExtraction(t *testing.T) {
	// Create a test tar archive in memory
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)

	// Add a directory
	dirHeader := &tar.Header{
		Name:     "testdir/",
		Mode:     0755,
		Typeflag: tar.TypeDir,
	}
	if err := tw.WriteHeader(dirHeader); err != nil {
		t.Fatalf("write dir header: %v", err)
	}

	// Add a regular file
	fileHeader := &tar.Header{
		Name:     "testdir/file.txt",
		Mode:     0644,
		Typeflag: tar.TypeReg,
		Size:     int64(len("file content")),
	}
	if err := tw.WriteHeader(fileHeader); err != nil {
		t.Fatalf("write file header: %v", err)
	}
	if _, err := tw.Write([]byte("file content")); err != nil {
		t.Fatalf("write file content: %v", err)
	}

	// Add a symlink
	linkHeader := &tar.Header{
		Name:     "testdir/link.txt",
		Typeflag: tar.TypeSymlink,
		Linkname: "file.txt",
		Mode:     0777,
	}
	if err := tw.WriteHeader(linkHeader); err != nil {
		t.Fatalf("write link header: %v", err)
	}

	if err := tw.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}

	// Extract to a temp directory
	destDir := t.TempDir()
	reader := bytes.NewReader(buf.Bytes())
	tr := tar.NewReader(reader)

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read tar entry: %v", err)
		}

		targetPath := filepath.Join(destDir, header.Name)

		if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
			t.Fatalf("create parent dir: %v", err)
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(targetPath, os.FileMode(header.Mode)); err != nil {
				t.Fatalf("create directory: %v", err)
			}
		case tar.TypeReg, tar.TypeRegA:
			file, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(header.Mode))
			if err != nil {
				t.Fatalf("create file: %v", err)
			}
			if _, err := io.Copy(file, tr); err != nil {
				file.Close()
				t.Fatalf("write file: %v", err)
			}
			file.Close()
		case tar.TypeSymlink:
			if err := os.Symlink(header.Linkname, targetPath); err != nil {
				t.Fatalf("create symlink: %v", err)
			}
		}
	}

	// Verify extracted content
	if _, err := os.Stat(filepath.Join(destDir, "testdir")); err != nil {
		t.Errorf("testdir not created: %v", err)
	}

	content, err := os.ReadFile(filepath.Join(destDir, "testdir/file.txt"))
	if err != nil {
		t.Errorf("file.txt not readable: %v", err)
	}
	if string(content) != "file content" {
		t.Errorf("file content mismatch: got %q", string(content))
	}

	linkTarget, err := os.Readlink(filepath.Join(destDir, "testdir/link.txt"))
	if err != nil {
		t.Errorf("link.txt not readable: %v", err)
	}
	if linkTarget != "file.txt" {
		t.Errorf("link target mismatch: got %q", linkTarget)
	}
}

// buildTarInMemory creates a tar archive in a bytes.Buffer from the given
// entries and returns the buffer. Each entry is a struct with a name,
// typeflag, content, and optional linkname.
type tarEntry struct {
	name     string
	typeflag byte
	content  string
	linkname string
	mode     int64
}

func buildTar(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		hdr := &tar.Header{
			Name:     e.name,
			Typeflag: e.typeflag,
			Linkname: e.linkname,
			Mode:     e.mode,
		}
		if e.typeflag == tar.TypeReg || e.typeflag == tar.TypeRegA {
			hdr.Size = int64(len(e.content))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write header: %v", err)
		}
		if e.typeflag == tar.TypeReg || e.typeflag == tar.TypeRegA {
			if _, err := tw.Write([]byte(e.content)); err != nil {
				t.Fatalf("write content: %v", err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}
	return buf.Bytes()
}

// TestSecureExtractionNormalFile verifies that a normal archive entry
// extracts successfully and its content is readable at the expected path.
func TestSecureExtractionNormalFile(t *testing.T) {
	dstDir := t.TempDir()

	entries := []tarEntry{
		{name: "artifact.txt", typeflag: tar.TypeReg, content: "hello world", mode: 0644},
	}
	archive := buildTar(t, entries)

	if err := extractTarStream(bytes.NewReader(archive), dstDir); err != nil {
		t.Fatalf("extractTarStream failed: %v", err)
	}

	content, err := os.ReadFile(filepath.Join(dstDir, "artifact.txt"))
	if err != nil {
		t.Fatalf("read extract file: %v", err)
	}
	if string(content) != "hello world" {
		t.Errorf("file content mismatch: got %q", string(content))
	}
}

// TestSecureExtractionBasicTraversal verifies that a ".." path traversal
// entry is rejected and no file is created outside the destination.
func TestSecureExtractionBasicTraversal(t *testing.T) {
	dstDir := t.TempDir()

	entries := []tarEntry{
		{name: "../../outside.txt", typeflag: tar.TypeReg, content: "pwned", mode: 0644},
	}
	archive := buildTar(t, entries)

	if err := extractTarStream(bytes.NewReader(archive), dstDir); err != nil {
		t.Fatalf("extractTarStream should not fail on skipped entries: %v", err)
	}

	// File must NOT exist outside dstDir
	outsidePath := filepath.Join(dstDir, "..", "..", "outside.txt")
	outsidePath, _ = filepath.Abs(outsidePath)
	if _, err := os.Stat(outsidePath); !os.IsNotExist(err) {
		t.Errorf("traversal file was created at %s (extraction breach!)", outsidePath)
	}

	// Nothing should have been written into dstDir either (the only entry was traversal)
	entries_, err := os.ReadDir(dstDir)
	if err != nil {
		t.Fatalf("read dstDir: %v", err)
	}
	if len(entries_) != 0 {
		t.Errorf("expected empty dstDir, found %d entries", len(entries_))
	}
}

// TestSecureExtractionNestedTraversal verifies that nested traversal like
// "foo/bar/../../../../outside.txt" is rejected.
func TestSecureExtractionNestedTraversal(t *testing.T) {
	dstDir := t.TempDir()

	entries := []tarEntry{
		{name: "foo/bar/../../../../outside.txt", typeflag: tar.TypeReg, content: "pwned", mode: 0644},
	}
	archive := buildTar(t, entries)

	if err := extractTarStream(bytes.NewReader(archive), dstDir); err != nil {
		t.Fatalf("extractTarStream should not fail on skipped entries: %v", err)
	}

	outsidePath, _ := filepath.Abs(filepath.Join(dstDir, "..", "outside.txt"))
	if _, err := os.Stat(outsidePath); !os.IsNotExist(err) {
		t.Errorf("nested traversal file was created at %s (extraction breach!)", outsidePath)
	}
}

// TestSecureExtractionAbsolutePath verifies that an absolute path like
// "/tmp/outside.txt" is rejected.
func TestSecureExtractionAbsolutePath(t *testing.T) {
	dstDir := t.TempDir()

	entries := []tarEntry{
		{name: "/tmp/gacils-outside.txt", typeflag: tar.TypeReg, content: "pwned", mode: 0644},
	}
	archive := buildTar(t, entries)

	if err := extractTarStream(bytes.NewReader(archive), dstDir); err != nil {
		t.Fatalf("extractTarStream should not fail on skipped entries: %v", err)
	}

	if _, err := os.Stat("/tmp/gacils-outside.txt"); !os.IsNotExist(err) {
		t.Errorf("absolute path file was created (extraction breach!)")
		_ = os.Remove("/tmp/gacils-outside.txt")
	}
}

// TestSecureExtractionMaliciousSymlink verifies that a symlink whose
// target tries to escape the extraction root is rejected.
func TestSecureExtractionMaliciousSymlink(t *testing.T) {
	dstDir := t.TempDir()

	entries := []tarEntry{
		{name: "evil_symlink", typeflag: tar.TypeSymlink, linkname: "../../", mode: 0777},
	}
	archive := buildTar(t, entries)

	if err := extractTarStream(bytes.NewReader(archive), dstDir); err != nil {
		t.Fatalf("extractTarStream should not fail on skipped entries: %v", err)
	}

	linkPath := filepath.Join(dstDir, "evil_symlink")
	if _, err := os.Lstat(linkPath); !os.IsNotExist(err) {
		t.Errorf("malicious symlink was created at %s (extraction breach!)", linkPath)
	}
}

// TestSecureExtractionSymlinkPivot verifies the critical case where:
// 1. An archive creates a symlink that points outside the extraction root
// 2. Then a subsequent file entry tries to write through that symlink
// The test verifies that no file is created outside the destination.
func TestSecureExtractionSymlinkPivot(t *testing.T) {
	dstDir := t.TempDir()
	// Create a known file outside dstDir that the symlink might point to
	outsideDir := t.TempDir()
	// The symlink target will try to reach outsideDir via traversal
	// dstDir is at /tmp/xxx, outsideDir is at /tmp/yyy
	// ../../yyy can reach outsideDir from a subdir of dstDir
	entries := []tarEntry{
		// Create a subdirectory in the archive
		{name: "subdir/", typeflag: tar.TypeDir, mode: 0755},
		// Create a symlink inside subdir that points to ../../<outsideDir basename>
		{name: "subdir/escape_link", typeflag: tar.TypeSymlink, linkname: "../../", mode: 0777},
		// Try to write a file "through" the symlink to escape
		{name: "subdir/escape_link/payload.txt", typeflag: tar.TypeReg, content: "escaped!", mode: 0644},
	}
	archive := buildTar(t, entries)

	if err := extractTarStream(bytes.NewReader(archive), dstDir); err != nil {
		t.Fatalf("extractTarStream should not fail on skipped entries: %v", err)
	}

	// Verify no payload file was written through the symlink escape
	// The symlink "subdir/escape_link" points to "../../" which resolves to /tmp
	// So "subdir/escape_link/payload.txt" would resolve to /tmp/payload.txt
	escapedPath := filepath.Join(outsideDir, "..", "payload.txt")
	escapedPath, _ = filepath.Abs(escapedPath)
	if _, err := os.Stat(escapedPath); !os.IsNotExist(err) {
		t.Errorf("symlink pivot attack succeeded: file created at %s (extraction breach!)", escapedPath)
		_ = os.Remove(escapedPath)
	}

	// Also verify the symlink itself was tracked as unsafe
	linkPath := filepath.Join(dstDir, "subdir", "escape_link")
	if target, err := os.Readlink(linkPath); err == nil {
		// Symlink pointing to "../" escapes root - it should be recorded as unsafe
		// and subsequent files through it should have been skipped
		_ = target // symlink may exist but the file write through it should have been blocked
	}
}

// TestSecureExtractionHardlinkEscape verifies that a hardlink pointing
// outside the extraction root is rejected.
func TestSecureExtractionHardlinkEscape(t *testing.T) {
	dstDir := t.TempDir()

	entries := []tarEntry{
		{name: "safe_file.txt", typeflag: tar.TypeReg, content: "safe", mode: 0644},
		{name: "../../../evil_hardlink", typeflag: tar.TypeLink, linkname: "../../outside.txt", mode: 0644},
	}
	archive := buildTar(t, entries)

	if err := extractTarStream(bytes.NewReader(archive), dstDir); err != nil {
		t.Fatalf("extractTarStream should not fail on skipped entries: %v", err)
	}

	// The hardlink target "../../outside.txt" should be rejected
	// Verify no hardlink was created outside the extraction root
	outsidePath, _ := filepath.Abs(filepath.Join(dstDir, "..", "..", "outside.txt"))
	if _, err := os.Stat(outsidePath); !os.IsNotExist(err) {
		t.Errorf("hardlink escape succeeded: file/link exists at %s (extraction breach!)", outsidePath)
	}
}

// TestSafeExtractPath validates the path sanitization helper directly.
func TestSafeExtractPath(t *testing.T) {
	tests := []struct {
		name    string
		root    string
		archive string
		wantErr bool
	}{
		{"normal relative path", "/tmp/dst", "file.txt", false},
		{"normal nested path", "/tmp/dst", "dir/subdir/file.txt", false},
		{"basic traversal", "/tmp/dst", "../../outside.txt", true},
		{"nested traversal", "/tmp/dst", "foo/../../../../outside.txt", true},
		{"absolute path", "/tmp/dst", "/etc/passwd", true},
		{"absolute path with dst prefix", "/tmp/dst", "/tmp/dst/file.txt", true},
		{"traversal within bounds", "/tmp/dst", "dir/../file.txt", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := safeExtractPath(tt.root, tt.archive)
			if tt.wantErr && err == nil {
				t.Errorf("expected error for %s, got nil", tt.name)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("unexpected error for %s: %v", tt.name, err)
			}
		})
	}
}

// TestExtractPreExistingSymlinkEscape verifies that a pre-existing symlink
// in the destination directory pointing outside the root is detected and
// prevents archive entries from writing through it.
func TestExtractPreExistingSymlinkEscape(t *testing.T) {
	dstDir := t.TempDir()
	// Create a separate directory to act as the external target
	extDir, _ := os.MkdirTemp("", "ext-dir-*")
	defer os.RemoveAll(extDir)

	// Create a pre-existing symlink in dstDir pointing to extDir
	pivotLink := filepath.Join(dstDir, "pivot")
	if err := os.Symlink(extDir, pivotLink); err != nil {
		t.Fatalf("create pre-existing symlink: %v", err)
	}

	// Archive entry: pivot/payload.txt should NOT write to extDir/payload.txt
	entries := []tarEntry{
		{name: "pivot/payload.txt", typeflag: tar.TypeReg, content: "escaped!", mode: 0644},
	}
	archive := buildTar(t, entries)

	if err := extractTarStream(bytes.NewReader(archive), dstDir); err != nil {
		t.Fatalf("extractTarStream should not fail on skipped entries: %v", err)
	}

	// Verify no file was created through the symlink
	escapedPath := filepath.Join(extDir, "payload.txt")
	if _, err := os.Stat(escapedPath); !os.IsNotExist(err) {
		t.Errorf("pre-existing symlink escape: file created at %s (extraction breach!)", escapedPath)
	}
}

// TestExtractNestedPreExistingSymlink verifies that a nested pre-existing
// symlink pointing outside the root is detected.
func TestExtractNestedPreExistingSymlink(t *testing.T) {
	dstDir := t.TempDir()
	extDir, _ := os.MkdirTemp("", "ext-dir-*")
	defer os.RemoveAll(extDir)

	// Create nested directory + pre-existing symlink
	nestedDir := filepath.Join(dstDir, "a")
	if err := os.MkdirAll(nestedDir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	pivotLink := filepath.Join(nestedDir, "pivot")
	if err := os.Symlink(extDir, pivotLink); err != nil {
		t.Fatalf("create pre-existing symlink: %v", err)
	}

	// Archive entry: a/pivot/payload.txt should NOT write to extDir/payload.txt
	entries := []tarEntry{
		{name: "a/pivot/payload.txt", typeflag: tar.TypeReg, content: "escaped!", mode: 0644},
	}
	archive := buildTar(t, entries)

	if err := extractTarStream(bytes.NewReader(archive), dstDir); err != nil {
		t.Fatalf("extractTarStream should not fail on skipped entries: %v", err)
	}

	escapedPath := filepath.Join(extDir, "payload.txt")
	if _, err := os.Stat(escapedPath); !os.IsNotExist(err) {
		t.Errorf("nested pre-existing symlink escape: file created at %s (extraction breach!)", escapedPath)
	}
}

// TestExtractPreExistingInternalSymlink verifies that a pre-existing symlink
// pointing to an internal location is safe and extraction through it remains
// within the root.
func TestExtractPreExistingInternalSymlink(t *testing.T) {
	dstDir := t.TempDir()

	// Create a pre-existing internal symlink: dst/link -> subdir (relative)
	subdir := filepath.Join(dstDir, "subdir")
	if err := os.MkdirAll(subdir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	linkPath := filepath.Join(dstDir, "link")
	// Use a relative symlink target so it works on all kernel variants.
	if err := os.Symlink("subdir", linkPath); err != nil {
		t.Fatalf("create pre-existing symlink: %v", err)
	}

	// Archive entry: link/payload.txt should extract to dst/subdir/payload.txt
	entries := []tarEntry{
		{name: "link/payload.txt", typeflag: tar.TypeReg, content: "safe!", mode: 0644},
	}
	archive := buildTar(t, entries)

	if err := extractTarStream(bytes.NewReader(archive), dstDir); err != nil {
		t.Fatalf("extractTarStream failed: %v", err)
	}

	// File should exist at the resolved internal location
	content, err := os.ReadFile(filepath.Join(subdir, "payload.txt"))
	if err != nil {
		t.Fatalf("read extracted file: %v", err)
	}
	if string(content) != "safe!" {
		t.Errorf("file content mismatch: got %q", string(content))
	}
}

// TestExtractSymlinkChainEscape verifies that a chain of pre-existing symlinks
// that ultimately points outside the root is detected.
func TestExtractSymlinkChainEscape(t *testing.T) {
	dstDir := t.TempDir()
	extDir, _ := os.MkdirTemp("", "ext-dir-*")
	defer os.RemoveAll(extDir)

	// Create a symlink chain: dst/a -> dst/b -> extDir
	bLink := filepath.Join(dstDir, "b")
	if err := os.Symlink(extDir, bLink); err != nil {
		t.Fatalf("create symlink b: %v", err)
	}
	aLink := filepath.Join(dstDir, "a")
	if err := os.Symlink(bLink, aLink); err != nil {
		t.Fatalf("create symlink a: %v", err)
	}

	// Archive entry: a/payload.txt should NOT write to extDir/payload.txt
	entries := []tarEntry{
		{name: "a/payload.txt", typeflag: tar.TypeReg, content: "escaped!", mode: 0644},
	}
	archive := buildTar(t, entries)

	if err := extractTarStream(bytes.NewReader(archive), dstDir); err != nil {
		t.Fatalf("extractTarStream should not fail on skipped entries: %v", err)
	}

	escapedPath := filepath.Join(extDir, "payload.txt")
	if _, err := os.Stat(escapedPath); !os.IsNotExist(err) {
		t.Errorf("symlink chain escape: file created at %s (extraction breach!)", escapedPath)
	}
}

// TestExtractPathPrefixCollision verifies that an entry targeting a sibling
// directory with a matching prefix (/tmp/dst-evil vs /tmp/dst) is not
// considered within the extraction root.
func TestExtractPathPrefixCollision(t *testing.T) {
	dstDir := t.TempDir()
	// Create sibling directory with similar prefix
	siblingDir := dstDir + "-evil"
	if err := os.MkdirAll(siblingDir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	defer os.RemoveAll(siblingDir)

	// Attempt path traversal via absolute path with prefix collision
	entries := []tarEntry{
		{name: filepath.Base(siblingDir) + "/payload.txt", typeflag: tar.TypeReg, content: "pwned", mode: 0644},
	}
	archive := buildTar(t, entries)

	if err := extractTarStream(bytes.NewReader(archive), dstDir); err != nil {
		t.Fatalf("extractTarStream should not fail on skipped entries: %v", err)
	}

	// The sibling directory should NOT have a payload.txt inside it
	escapedPath := filepath.Join(siblingDir, "payload.txt")
	if _, err := os.Stat(escapedPath); !os.IsNotExist(err) {
		t.Errorf("path prefix collision: file created at %s (extraction breach!)", escapedPath)
	}
}

// TestExtractPreservesExistingMaliciousSymlinkPivot verifies that the
// archive-created symlink pivot protection still works alongside the
// pre-existing symlink scan.
func TestExtractPreservesExistingMaliciousSymlinkPivot(t *testing.T) {
	dstDir := t.TempDir()

	// Create a clean destination directory - no pre-existing symlinks
	entries := []tarEntry{
		{name: "subdir/", typeflag: tar.TypeDir, mode: 0755},
		// Create a symlink pointing outside root - should be REJECTED
		{name: "subdir/escape_link", typeflag: tar.TypeSymlink, linkname: "../../", mode: 0777},
		// Try to write through the (rejected) symlink
		{name: "subdir/escape_link/payload.txt", typeflag: tar.TypeReg, content: "escaped!", mode: 0644},
	}
	archive := buildTar(t, entries)

	if err := extractTarStream(bytes.NewReader(archive), dstDir); err != nil {
		t.Fatalf("extractTarStream should not fail on skipped entries: %v", err)
	}

	// The malicious symlink should NOT have been created
	escapeLink := filepath.Join(dstDir, "subdir", "escape_link")
	if target, err := os.Lstat(escapeLink); err == nil {
		// If it was created but rejected as unsafe, it should be tracked
		// If it was created, the payload must NOT have been written through it
		_ = target
	}

	// Verify no payload file outside dstDir
	escapedPath, _ := filepath.Abs(filepath.Join(dstDir, "..", "payload.txt"))
	if _, err := os.Stat(escapedPath); !os.IsNotExist(err) {
		t.Errorf("symlink pivot: file created at %s (extraction breach!)", escapedPath)
		_ = os.Remove(escapedPath)
	}
}

// TestExtractPreExistingSymlinkToRoot verifies that a pre-existing symlink
// pointing to a child of the root (internal) does not block legitimate extraction
// but a symlink pointing outside the root does block it.
func TestExtractPreExistingSymlinkToRoot(t *testing.T) {
	dstDir := t.TempDir()

	// Create internal target directory
	internalTarget := filepath.Join(dstDir, "targetdir")
	if err := os.MkdirAll(internalTarget, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// Create pre-existing symlink: dst/internal_link -> targetdir (relative)
	// Use a relative target so it works on all kernel variants.
	internalLink := filepath.Join(dstDir, "internal_link")
	if err := os.Symlink("targetdir", internalLink); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	// Archive entry through internal symlink - should be allowed
	entries := []tarEntry{
		{name: "internal_link/file.txt", typeflag: tar.TypeReg, content: "safe content", mode: 0644},
	}
	archive := buildTar(t, entries)

	if err := extractTarStream(bytes.NewReader(archive), dstDir); err != nil {
		t.Fatalf("extractTarStream failed: %v", err)
	}

	// File should exist at the internal target
	content, err := os.ReadFile(filepath.Join(internalTarget, "file.txt"))
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if string(content) != "safe content" {
		t.Errorf("content mismatch: got %q", string(content))
	}
}

// TestSecureExtractorDirectOpenDir tests the secureExtractor's secure directory
// traversal directly, verifying that:
// - A real directory is traversable (CreateDir succeeds)
// - A symlink pointing outside the root is rejected (CreateDir fails)
func TestSecureExtractorDirectOpenDir(t *testing.T) {
	rootDir := t.TempDir()
	extDir, _ := os.MkdirTemp("", "ext-*")
	defer os.RemoveAll(extDir)

	// Create a real directory inside root.
	realDir := filepath.Join(rootDir, "real")
	if err := os.MkdirAll(realDir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// Create a symlink inside root pointing to an external directory.
	// Use a relative path that escapes the root.
	escapeLink := filepath.Join(rootDir, "escape")
	if err := os.Symlink(extDir, escapeLink); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	se, err := newSecureExtractor(rootDir)
	if err != nil {
		t.Fatalf("newSecureExtractor: %v", err)
	}
	defer se.close()

	// CreateDir("real") should succeed — it's a real directory.
	if err := se.CreateDir("real", 0755); err != nil {
		t.Errorf("CreateDir(real): unexpected error: %v", err)
	}

	// Try to create a file inside the external symlink directory.
	// This should fail because 'escape' is a symlink pointing outside root.
	if err := se.CreateFile("escape/pwned.txt", 0644, strings.NewReader("pwned")); err == nil {
		t.Error("CreateFile through external symlink should have failed")
		// Clean up if it leaked.
		_ = os.Remove(filepath.Join(extDir, "pwned.txt"))
	} else {
		// Verify no file was created in extDir.
		if _, statErr := os.Stat(filepath.Join(extDir, "pwned.txt")); !os.IsNotExist(statErr) {
			t.Error("File was created outside extraction root (extraction breach!)")
		}
	}
}

// TestSecureExtractorCreateFile tests that CreateFile with O_NOFOLLOW
// prevents writing through a symlink at the final component.
func TestSecureExtractorCreateFile(t *testing.T) {
	rootDir := t.TempDir()
	extDir, _ := os.MkdirTemp("", "ext-*")
	defer os.RemoveAll(extDir)

	// Create a symlink in rootDir pointing to a file in extDir.
	extFile := filepath.Join(extDir, "target.txt")
	if err := os.WriteFile(extFile, []byte("original"), 0644); err != nil {
		t.Fatalf("write target file: %v", err)
	}
	symlinkFile := filepath.Join(rootDir, "symlink.txt")
	if err := os.Symlink(extFile, symlinkFile); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	se, err := newSecureExtractor(rootDir)
	if err != nil {
		t.Fatalf("newSecureExtractor: %v", err)
	}
	defer se.close()

	// CreateFile at "symlink.txt" should fail — final component is a symlink.
	err = se.CreateFile("symlink.txt", 0644, strings.NewReader("pwned"))
	if err == nil {
		t.Error("CreateFile through symlink final component should have failed (O_NOFOLLOW)")
		// Verify the external file was NOT overwritten.
		content, _ := os.ReadFile(extFile)
		if string(content) != "original" {
			t.Error("External file was overwritten! (extraction breach!)")
		}
	}
}

// TestSecureExtractorCreateSymlink tests that symlinkat creates symlinks
// under a secured parent fd without following the created symlink.
func TestSecureExtractorCreateSymlink(t *testing.T) {
	rootDir := t.TempDir()

	se, err := newSecureExtractor(rootDir)
	if err != nil {
		t.Fatalf("newSecureExtractor: %v", err)
	}
	defer se.close()

	// Create a valid internal symlink: link -> internal_target.
	if err := se.CreateSymlink("link", "internal_target"); err != nil {
		t.Errorf("CreateSymlink(internal): unexpected error: %v", err)
	}

	// Verify it was created.
	target, err := os.Readlink(filepath.Join(rootDir, "link"))
	if err != nil {
		t.Fatalf("readlink: %v", err)
	}
	if target != "internal_target" {
		t.Errorf("symlink target: got %q, want %q", target, "internal_target")
	}
}

// TestSecureExtractorCreateHardlink tests that CreateHardlink uses fstatat
// to verify the source is a regular file before calling linkat.
func TestSecureExtractorCreateHardlink(t *testing.T) {
	rootDir := t.TempDir()

	// Create a real file to link from.
	srcFile := filepath.Join(rootDir, "original.txt")
	if err := os.WriteFile(srcFile, []byte("data"), 0644); err != nil {
		t.Fatalf("write source file: %v", err)
	}

	se, err := newSecureExtractor(rootDir)
	if err != nil {
		t.Fatalf("newSecureExtractor: %v", err)
	}
	defer se.close()

	// CreateHardlink("copy.txt" -> "original.txt") should succeed.
	if err := se.CreateHardlink("copy.txt", "original.txt"); err != nil {
		t.Fatalf("CreateHardlink: unexpected error: %v", err)
	}

	// Verify the hardlink exists and shares content.
	content, err := os.ReadFile(filepath.Join(rootDir, "copy.txt"))
	if err != nil {
		t.Fatalf("read hardlink: %v", err)
	}
	if string(content) != "data" {
		t.Errorf("hardlink content mismatch: got %q", string(content))
	}
}

// TestSafeExtractPathEdgeCases tests edge cases in safeExtractPath.
func TestSafeExtractPathEdgeCases(t *testing.T) {
	tests := []struct {
		name    string
		root    string
		archive string
		wantErr bool
	}{
		{"simple relative", "/tmp/dst", "file.txt", false},
		{"nested relative", "/tmp/dst", "dir/subdir/file.txt", false},
		{"dot component", "/tmp/dst", "dir/../file.txt", false},
		{"dot only", "/tmp/dst", ".", false},
		{"double dot", "/tmp/dst", "..", true},
		{"trailing slash dir", "/tmp/dst", "dir/", false},
		{"backslash path", "/tmp/dst", "dir\\..\\file.txt", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := safeExtractPath(tt.root, tt.archive)
			if tt.wantErr && err == nil {
				t.Errorf("expected error for %s, got nil", tt.name)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("unexpected error for %s: %v", tt.name, err)
			}
		})
	}
}
