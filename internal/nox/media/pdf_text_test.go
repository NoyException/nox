package media

import (
	"fmt"
	"strings"
	"testing"
)

func TestParsePDFTextDocument_ReturnsPerPageText(t *testing.T) {
	doc, err := ParsePDFTextDocument([]byte(minimalTestPDFPages("first page", "second page")))
	if err != nil {
		t.Fatalf("ParsePDFTextDocument() error = %v", err)
	}
	if doc.PageCount != 2 {
		t.Fatalf("PageCount = %d, want 2", doc.PageCount)
	}
	if len(doc.Pages) != 2 {
		t.Fatalf("len(Pages) = %d, want 2", len(doc.Pages))
	}
	if doc.Pages[0].PageNumber != 1 || !strings.Contains(doc.Pages[0].Text, "first page") {
		t.Fatalf("unexpected first page: %#v", doc.Pages[0])
	}
	if doc.Pages[1].PageNumber != 2 || !strings.Contains(doc.Pages[1].Text, "second page") {
		t.Fatalf("unexpected second page: %#v", doc.Pages[1])
	}
}

func TestStoreImportBytes_PDFPersistsPageCount(t *testing.T) {
	store := NewStore(t.TempDir())
	if store == nil {
		t.Fatal("expected media store")
	}
	meta, err := store.ImportBytes("sample.pdf", []byte(minimalTestPDFPages("one", "two", "three")))
	if err != nil {
		t.Fatalf("ImportBytes() error = %v", err)
	}
	if meta.PageCount != 3 {
		t.Fatalf("meta.PageCount = %d, want 3", meta.PageCount)
	}
	stored, err := store.Stat(meta.ID)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if stored.PageCount != 3 {
		t.Fatalf("stored.PageCount = %d, want 3", stored.PageCount)
	}
}

func minimalTestPDFPages(pages ...string) string {
	if len(pages) == 0 {
		pages = []string{""}
	}
	fontObjectNumber := 3 + len(pages)*2
	objects := make([]string, 0, fontObjectNumber)
	objects = append(objects,
		"<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", pageKidsList(len(pages)), len(pages)),
	)
	for i, pageText := range pages {
		pageObjectNumber := 3 + i*2
		contentObjectNumber := pageObjectNumber + 1
		objects = append(objects,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 144] /Contents %d 0 R /Resources << /Font << /F1 %d 0 R >> >> >>", contentObjectNumber, fontObjectNumber),
			pdfContentStreamObject(pageText),
		)
	}
	objects = append(objects, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, 0, len(objects))
	for i, obj := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	xrefOffset := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n", len(objects)+1)
	b.WriteString("0000000000 65535 f \n")
	for _, offset := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Root 1 0 R /Size %d >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xrefOffset)
	return b.String()
}

func pageKidsList(pageCount int) string {
	kids := make([]string, 0, pageCount)
	for i := 0; i < pageCount; i++ {
		kids = append(kids, fmt.Sprintf("%d 0 R", 3+i*2))
	}
	return strings.Join(kids, " ")
}

func pdfContentStreamObject(text string) string {
	escaped := strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`).Replace(text)
	stream := "BT\n/F1 24 Tf\n72 72 Td\n(" + escaped + ") Tj\nET\n"
	return fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream)
}
