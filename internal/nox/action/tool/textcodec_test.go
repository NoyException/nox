package tool

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

func TestApplyPatch_UpdatePreservesUTF8BOM(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "bom.txt")
	if err := os.WriteFile(path, append([]byte{0xEF, 0xBB, 0xBF}, []byte("old\nkeep\n")...), 0o644); err != nil {
		t.Fatal(err)
	}

	doc, err := ParseApplyPatchDocument(strings.TrimSpace(`
*** Begin Patch
*** Update File: bom.txt
@@
-old
+new
 keep
*** End Patch
`))
	if err != nil {
		t.Fatalf("ParseApplyPatchDocument: %v", err)
	}
	if _, err := ApplyPatch(root, doc); err != nil {
		t.Fatalf("ApplyPatch: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 3 || data[0] != 0xEF || data[1] != 0xBB || data[2] != 0xBF {
		t.Fatalf("expected UTF-8 BOM, got %v", data[:minInt(len(data), 3)])
	}
	if got := string(data[3:]); got != "new\nkeep\n" {
		t.Fatalf("text=%q", got)
	}
}

func TestApplyPatch_UpdatePreservesUTF16LEBOM(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "utf16le.txt")
	if err := os.WriteFile(path, encodeUTF16ForTest("old\r\nkeep\r\n", true, true), 0o644); err != nil {
		t.Fatal(err)
	}

	doc, err := ParseApplyPatchDocument(strings.TrimSpace(`
*** Begin Patch
*** Update File: utf16le.txt
@@
-old
+new
 keep
*** End Patch
`))
	if err != nil {
		t.Fatalf("ParseApplyPatchDocument: %v", err)
	}
	if _, err := ApplyPatch(root, doc); err != nil {
		t.Fatalf("ApplyPatch: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xFE {
		t.Fatalf("expected UTF-16LE BOM, got %v", data[:minInt(len(data), 2)])
	}
	text := decodeUTF16LEForTest(t, data)
	if text != "new\r\nkeep\r\n" {
		t.Fatalf("text=%q", text)
	}
}

func TestApplyPatch_UpdatePreservesGBK(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "gbk.txt")
	data, err := encodeGBKForTest("你好\r\n旧行\r\n")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	doc, err := ParseApplyPatchDocument(strings.TrimSpace(`
*** Begin Patch
*** Update File: gbk.txt
@@
 你好
-旧行
+新行
*** End Patch
`))
	if err != nil {
		t.Fatalf("ParseApplyPatchDocument: %v", err)
	}
	if _, err := ApplyPatch(root, doc); err != nil {
		t.Fatalf("ApplyPatch: %v", err)
	}

	updated, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text, err := decodeWithEncoding(updated, simplifiedchinese.GBK)
	if err != nil {
		t.Fatalf("decode GBK: %v", err)
	}
	if text != "你好\r\n新行\r\n" {
		t.Fatalf("text=%q", text)
	}
}

func TestApplyPatch_UpdateFailsWhenNewContentCannotBeEncodedBackToGBK(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "gbk.txt")
	data, err := encodeGBKForTest("旧行\n")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	doc, err := ParseApplyPatchDocument(strings.TrimSpace(`
*** Begin Patch
*** Update File: gbk.txt
@@
-旧行
+emoji 😀
*** End Patch
`))
	if err != nil {
		t.Fatalf("ParseApplyPatchDocument: %v", err)
	}
	_, err = ApplyPatch(root, doc)
	if err == nil {
		t.Fatal("expected ApplyPatch to fail")
	}
	if !strings.Contains(err.Error(), "cannot be encoded back to GBK/GB2312") {
		t.Fatalf("err=%q", err)
	}
}

func encodeUTF16ForTest(text string, littleEndian bool, withBOM bool) []byte {
	u16 := utf16.Encode([]rune(text))
	out := make([]byte, 0, len(u16)*2+2)
	if withBOM {
		if littleEndian {
			out = append(out, 0xFF, 0xFE)
		} else {
			out = append(out, 0xFE, 0xFF)
		}
	}
	for _, r := range u16 {
		lo := byte(r)
		hi := byte(r >> 8)
		if littleEndian {
			out = append(out, lo, hi)
		} else {
			out = append(out, hi, lo)
		}
	}
	return out
}

func decodeUTF16LEForTest(t *testing.T, data []byte) string {
	t.Helper()
	text, err := decodeWithEncoding(data, unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM))
	if err != nil {
		t.Fatalf("decode UTF-16LE: %v", err)
	}
	return text
}

func encodeGBKForTest(text string) ([]byte, error) {
	out, _, err := transform.Bytes(simplifiedchinese.GBK.NewEncoder(), []byte(text))
	return out, err
}
