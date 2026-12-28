package document

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path, value string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertDisk(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Fatalf("disk = %q (%v), want %q", data, err, want)
	}
}

func TestOpenSaveReopenPreservesBOMAndMixedLineEndings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "中文 file.go")
	const original = "\ufeffpackage main\r\n// 中文🙂e\u0301\n// last\r"
	writeTestFile(t, path, original)
	opened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if !opened.Format.BOM || !bytes.Equal(opened.Endings, []byte{CRLF, LF, CR}) {
		t.Fatalf("bad encoding metadata: %+v", opened)
	}
	draft := Draft{strings.Replace(opened.Value, "中文", "测试", 1), opened.Endings, opened.Format, opened.Version}
	version, err := draft.Save("")
	if err != nil {
		t.Fatal(err)
	}
	assertDisk(t, path, strings.Replace(original, "中文", "测试", 1))
	reopened, err := Open(path)
	if err != nil || reopened.Value != draft.Value || !bytes.Equal(reopened.Endings, draft.Endings) {
		t.Fatalf("reopened: %+v (%v), draft: %+v", reopened, err, draft)
	}
	draft.Base, draft.Value = version, strings.Replace(draft.Value, "测试", "第二次", 1)
	if _, err := draft.Save(""); err != nil {
		t.Fatalf("save using returned baseline: %v", err)
	}
	assertDisk(t, path, strings.Replace(original, "中文", "第二次", 1))
}

func TestSaveRejectsExternalChangesEvenWithSameMtime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unchanged-size.go")
	writeTestFile(t, path, "before")
	opened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, "extern")
	if err := os.Chtimes(path, opened.Version.info.ModTime(), opened.Version.info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if _, err := opened.Version.Save([]byte("memory")); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale save = %v, want conflict", err)
	}
	assertDisk(t, path, "extern")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := opened.Version.Save([]byte("memory")); !errors.Is(err, ErrConflict) {
		t.Fatalf("save after removal = %v, want conflict", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("save recreated removed file: %v", err)
	}
}

func TestSaveAsNeverReplacesAndReturnsNewBaseline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "copy.txt")
	version, err := SaveAs(path, []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SaveAs(path, []byte("overwrite")); !errors.Is(err, ErrExists) {
		t.Fatalf("second Save As = %v, want exists", err)
	}
	assertDisk(t, path, "hello")
	if _, err := version.Save([]byte("new edit")); err != nil {
		t.Fatal(err)
	}
	assertDisk(t, path, "new edit")
	files, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(files) != 1 {
		t.Fatalf("temporary files left behind: %v (%v)", files, err)
	}
}

func TestExclusivePublicationDoesNotClobberConcurrentDestination(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "staged"), filepath.Join(dir, "destination")
	writeTestFile(t, from, "staged")
	writeTestFile(t, to, "external")
	if err := publishNew(from, to); !errors.Is(err, os.ErrExist) {
		t.Fatalf("publish racing with new target = %v", err)
	}
	assertDisk(t, to, "external")
}

func TestLargeFileShapeLimitsApplyOnReadAndSave(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "original.txt")
	const original = "original\r\n"
	writeTestFile(t, path, original)
	opened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	valid := bytes.Repeat([]byte("12345678901234567890123\r\n"), 200_000)
	if err := checkFileSize(valid); err != nil {
		t.Fatalf("CRLF counted twice: %v", err)
	}
	for _, bad := range [][]byte{append(valid, 'x'), bytes.Repeat([]byte("x"), MaxAnalysisBytes+1)} {
		if _, err := opened.Version.Save(bad); err == nil {
			t.Fatal("published a file that cannot be reopened")
		}
		assertDisk(t, path, original)
		other := filepath.Join(root, "other.txt")
		writeTestFile(t, other, string(bad))
		if _, err := Open(other); err == nil {
			t.Fatal("accepted a large file with an unsupported shape")
		}
	}
}

func TestOpenRefusesUnsupportedFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "not-text")
	for _, value := range []string{"\x00x", "\xff", strings.Repeat("x", MaxBytes+1)} {
		writeTestFile(t, path, value)
		if _, err := Open(path); err == nil {
			t.Fatal("opened invalid, binary or oversized UTF-8 document")
		}
	}
	if _, err := Open(dir); err == nil {
		t.Fatal("opened directory as a document")
	}
}
