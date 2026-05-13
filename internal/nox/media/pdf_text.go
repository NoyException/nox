package media

import (
	"bytes"
	"strings"

	pdf "github.com/ledongthuc/pdf"
)

type PDFPageText struct {
	PageNumber int    `json:"page_number"`
	Text       string `json:"text,omitempty"`
}

type PDFTextDocument struct {
	PageCount int           `json:"page_count,omitempty"`
	Pages     []PDFPageText `json:"pages,omitempty"`
}

func IsPDFMIMEType(mimeType string) bool {
	return strings.EqualFold(strings.TrimSpace(mimeType), "application/pdf")
}

func ExtractPDFText(data []byte) (string, error) {
	doc, err := ParsePDFTextDocument(data)
	if err != nil {
		return "", err
	}
	return doc.JoinedText(), nil
}

func ParsePDFTextDocument(data []byte) (PDFTextDocument, error) {
	reader, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return PDFTextDocument{}, err
	}
	pageCount := reader.NumPage()
	doc := PDFTextDocument{
		PageCount: pageCount,
		Pages:     make([]PDFPageText, 0, pageCount),
	}
	fonts := make(map[string]*pdf.Font)
	for pageNumber := 1; pageNumber <= pageCount; pageNumber++ {
		page := reader.Page(pageNumber)
		for _, name := range page.Fonts() {
			if _, ok := fonts[name]; ok {
				continue
			}
			font := page.Font(name)
			fonts[name] = &font
		}
		text, err := page.GetPlainText(fonts)
		if err != nil {
			return PDFTextDocument{}, err
		}
		text = normalizeExtractedPDFText(text)
		doc.Pages = append(doc.Pages, PDFPageText{
			PageNumber: pageNumber,
			Text:       text,
		})
	}
	return doc, nil
}

func (d PDFTextDocument) JoinedText() string {
	if len(d.Pages) == 0 {
		return ""
	}
	parts := make([]string, 0, len(d.Pages))
	for _, page := range d.Pages {
		if strings.TrimSpace(page.Text) == "" {
			continue
		}
		parts = append(parts, page.Text)
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n"))
}

func (d PDFTextDocument) NonEmptyPages() []PDFPageText {
	if len(d.Pages) == 0 {
		return nil
	}
	out := make([]PDFPageText, 0, len(d.Pages))
	for _, page := range d.Pages {
		if strings.TrimSpace(page.Text) == "" {
			continue
		}
		out = append(out, page)
	}
	return out
}

func normalizeExtractedPDFText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	lastBlank := false
	for _, line := range lines {
		line = strings.Join(strings.Fields(strings.TrimSpace(line)), " ")
		if line == "" {
			if lastBlank {
				continue
			}
			lastBlank = true
			out = append(out, "")
			continue
		}
		lastBlank = false
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
