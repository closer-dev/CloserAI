package knowledge

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

// docx создаёт в памяти минимальный ZIP для тестирования нашего извлекателя.
// Это не полный Word-документ: тестам достаточно контролируемого document.xml.
func docx(t *testing.T, xml string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	file, err := writer.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte(xml)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

// Отдельные w:t должны собраться в один текст без искусственных пробелов,
// а заголовок, переносы и текст ячейки — сохранить порядок.
func TestExtractDOCX(t *testing.T) {
	xml := `<w:document xmlns:w="` + wordNamespace + `"><w:body>
    <w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>Возврат</w:t></w:r></w:p>
    <w:p><w:r><w:t xml:space="preserve">Вернуть </w:t></w:r><w:r><w:t>товар</w:t><w:tab/><w:t>можно.</w:t><w:br/><w:t>Уточните срок.</w:t></w:r></w:p>
    <w:tbl><w:tr><w:tc><w:p><w:r><w:t>Ячейка</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
    </w:body></w:document>`
	got, err := Extract("rules.DOCX", docx(t, xml))
	if err != nil {
		t.Fatal(err)
	}
	want := "# Возврат\n\nВернуть товар\tможно.\nУточните срок.\n\nЯчейка"
	if got != want {
		t.Fatalf("получено %q, ожидалось %q", got, want)
	}
}

func TestExtractValidation(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{"x.txt", []byte(" \n")}, {"x.txt", []byte{0xff}}, {"x.txt", []byte("x\x00y")},
		{"x.pdf", []byte("text")}, {"x.docx", []byte("not zip")},
		{"x.docx", docx(t, `<w:document xmlns:w="`+wordNamespace+`"><w:p>`)},
		{"x.docx", docx(t, `<other/>`)},
		{"x.docx", docx(t, `<w:document xmlns:w="`+wordNamespace+`"/><other/>`)},
		{"x.txt", []byte(strings.Repeat("a", MaxFileBytes+1))},
		{"x.docx", docx(t, strings.Repeat("a", maxXMLBytes+1))},
	}
	for _, test := range tests {
		if _, err := Extract(test.name, test.data); err == nil {
			t.Fatalf("ожидалась ошибка для %s", test.name)
		}
	}
	got, err := Extract("x.txt", []byte("\uFEFFОдин\r\n\r\nДва\rТри "))
	if err != nil || got != "Один\n\nДва\nТри" {
		t.Fatalf("нормализация: %q, %v", got, err)
	}
}
