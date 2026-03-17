package tool

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

type TextEncoding string

const (
	textEncodingUTF8       TextEncoding = "utf-8"
	textEncodingUTF8BOM    TextEncoding = "utf-8-bom"
	textEncodingUTF16LE    TextEncoding = "utf-16le"
	textEncodingUTF16LEBOM TextEncoding = "utf-16le-bom"
	textEncodingUTF16BE    TextEncoding = "utf-16be"
	textEncodingUTF16BEBOM TextEncoding = "utf-16be-bom"
	textEncodingGBK        TextEncoding = "gbk"
)

type DecodedTextFile struct {
	Text       string
	Encoding   TextEncoding
	LineEnding string
}

var (
	utf8BOM    = []byte{0xEF, 0xBB, 0xBF}
	utf16LEBOM = []byte{0xFF, 0xFE}
	utf16BEBOM = []byte{0xFE, 0xFF}
)

func DecodeTextBytes(data []byte) (DecodedTextFile, error) {
	if bytes.HasPrefix(data, utf8BOM) {
		text := string(data[len(utf8BOM):])
		if !utf8.ValidString(text) {
			return DecodedTextFile{}, fmt.Errorf("apply_patch: unsupported text encoding: invalid UTF-8 after BOM")
		}
		return DecodedTextFile{Text: text, Encoding: textEncodingUTF8BOM, LineEnding: detectLineEnding(text)}, nil
	}
	if bytes.HasPrefix(data, utf16LEBOM) {
		text, err := decodeWithEncoding(data, unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM))
		if err != nil {
			return DecodedTextFile{}, fmt.Errorf("apply_patch: failed to decode UTF-16LE BOM text: %w", err)
		}
		return DecodedTextFile{Text: text, Encoding: textEncodingUTF16LEBOM, LineEnding: detectLineEnding(text)}, nil
	}
	if bytes.HasPrefix(data, utf16BEBOM) {
		text, err := decodeWithEncoding(data, unicode.UTF16(unicode.BigEndian, unicode.ExpectBOM))
		if err != nil {
			return DecodedTextFile{}, fmt.Errorf("apply_patch: failed to decode UTF-16BE BOM text: %w", err)
		}
		return DecodedTextFile{Text: text, Encoding: textEncodingUTF16BEBOM, LineEnding: detectLineEnding(text)}, nil
	}
	if enc, ok := detectUTF16WithoutBOM(data); ok {
		text, err := decodeWithEncoding(data, unicode.UTF16(utf16Endianness(enc), unicode.IgnoreBOM))
		if err == nil && looksLikeText(text) {
			return DecodedTextFile{Text: text, Encoding: enc, LineEnding: detectLineEnding(text)}, nil
		}
	}
	if bytes.IndexByte(data, 0x00) >= 0 {
		return DecodedTextFile{}, fmt.Errorf("apply_patch: unsupported text encoding: embedded NUL bytes and no recognizable UTF-16 BOM")
	}
	if utf8.Valid(data) {
		text := string(data)
		return DecodedTextFile{Text: text, Encoding: textEncodingUTF8, LineEnding: detectLineEnding(text)}, nil
	}
	text, err := decodeWithEncoding(data, simplifiedchinese.GBK)
	if err == nil && looksLikeText(text) {
		return DecodedTextFile{Text: text, Encoding: textEncodingGBK, LineEnding: detectLineEnding(text)}, nil
	}
	return DecodedTextFile{}, fmt.Errorf("apply_patch: unsupported text encoding: expected UTF-8, UTF-16, or GBK/GB2312 text")
}

func EncodeTextBytes(text string, enc TextEncoding) ([]byte, error) {
	switch enc {
	case textEncodingUTF8:
		return []byte(text), nil
	case textEncodingUTF8BOM:
		return append(append([]byte(nil), utf8BOM...), []byte(text)...), nil
	case textEncodingUTF16LE:
		return encodeWithEncoding(text, unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM))
	case textEncodingUTF16LEBOM:
		return encodeWithEncoding(text, unicode.UTF16(unicode.LittleEndian, unicode.UseBOM))
	case textEncodingUTF16BE:
		return encodeWithEncoding(text, unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM))
	case textEncodingUTF16BEBOM:
		return encodeWithEncoding(text, unicode.UTF16(unicode.BigEndian, unicode.UseBOM))
	case textEncodingGBK:
		out, err := encodeWithEncoding(text, simplifiedchinese.GBK)
		if err != nil {
			return nil, fmt.Errorf("apply_patch: file uses GBK/GB2312 and the updated content cannot be encoded back to GBK/GB2312: %w", err)
		}
		roundTrip, err := decodeWithEncoding(out, simplifiedchinese.GBK)
		if err != nil || roundTrip != text {
			return nil, fmt.Errorf("apply_patch: file uses GBK/GB2312 and the updated content cannot be encoded back to GBK/GB2312")
		}
		return out, nil
	default:
		return nil, fmt.Errorf("apply_patch: unsupported text encoding %q", enc)
	}
}

func SupportedTextEncodings() []TextEncoding {
	return []TextEncoding{
		textEncodingUTF8,
		textEncodingUTF8BOM,
		textEncodingUTF16LE,
		textEncodingUTF16LEBOM,
		textEncodingUTF16BE,
		textEncodingUTF16BEBOM,
		textEncodingGBK,
	}
}

func ParseTextEncoding(raw string) (TextEncoding, error) {
	normalized := TextEncoding(strings.TrimSpace(strings.ToLower(raw)))
	for _, item := range SupportedTextEncodings() {
		if normalized == item {
			return item, nil
		}
	}
	return "", fmt.Errorf("unsupported text encoding %q; available encodings: %s", raw, strings.Join(textEncodingNames(), ", "))
}

func decodeTextFile(data []byte) (DecodedTextFile, error) {
	return DecodeTextBytes(data)
}

func encodeTextFile(text string, enc TextEncoding) ([]byte, error) {
	return EncodeTextBytes(text, enc)
}

func textEncodingNames() []string {
	items := SupportedTextEncodings()
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, string(item))
	}
	return out
}

func decodeWithEncoding(data []byte, enc encoding.Encoding) (string, error) {
	out, _, err := transform.Bytes(enc.NewDecoder(), data)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func encodeWithEncoding(text string, enc encoding.Encoding) ([]byte, error) {
	out, _, err := transform.Bytes(enc.NewEncoder(), []byte(text))
	if err != nil {
		return nil, err
	}
	return out, nil
}

func detectUTF16WithoutBOM(data []byte) (TextEncoding, bool) {
	if len(data) < 4 || len(data)%2 != 0 {
		return "", false
	}
	evenZero := 0
	oddZero := 0
	pairs := len(data) / 2
	for i := 0; i < len(data); i += 2 {
		if data[i] == 0 {
			evenZero++
		}
		if data[i+1] == 0 {
			oddZero++
		}
	}
	switch {
	case oddZero*4 >= pairs && evenZero*8 <= pairs:
		return textEncodingUTF16LE, true
	case evenZero*4 >= pairs && oddZero*8 <= pairs:
		return textEncodingUTF16BE, true
	default:
		return "", false
	}
}

func utf16Endianness(enc TextEncoding) unicode.Endianness {
	if enc == textEncodingUTF16BE || enc == textEncodingUTF16BEBOM {
		return unicode.BigEndian
	}
	return unicode.LittleEndian
}

func looksLikeText(text string) bool {
	if text == "" {
		return true
	}
	badControl := 0
	for _, r := range text {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			continue
		case r < 0x20 || r == 0x7f:
			badControl++
		}
	}
	return badControl*20 <= len([]rune(text))
}

func detectLineEnding(text string) string {
	if strings.Contains(text, "\r\n") {
		return "\r\n"
	}
	return "\n"
}
