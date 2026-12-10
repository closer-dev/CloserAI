package parser

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
)

// MaxFileBytes ограничивает размер исходного файла до загрузки всего содержимого в память.
const MaxFileBytes = 10 << 20

// Размер распакованного XML ограничивается отдельно: маленький ZIP может сильно разрастись.
const maxXMLBytes = 16 << 20

// Проверяется полное пространство имён Word, а не только короткий префикс w:.
const wordNamespace = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"

// Extract возвращает нормализованный текст. Смещения чанков относятся к этому тексту.
// Имя используется для выбора формата; чтение файла или загрузку по HTTP выполняет вызывающий код.
func Extract(filename string, data []byte) (string, error) {
	if len(data) > MaxFileBytes {
		return "", fmt.Errorf("документ больше 10 MiB")
	}
	var text string
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".txt", ".md":
		// Не угадываем кодировку: ошибочное преобразование могло бы незаметно испортить текст.
		if !utf8.Valid(data) {
			return "", fmt.Errorf("TXT должен быть в UTF-8")
		}
		text = string(data)
	case ".pdf":
		var err error
		text, err = extractPDF(data)
		if err != nil {
			return "", err
		}
	case ".docx":
		var err error
		text, err = extractDOCX(data)
		if err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("поддерживаются PDF, TXT, MD и DOCX")
	}
	// Убираем служебный BOM и приводим переводы строк разных ОС к одному виду.
	// Внутренние пробелы и границы абзацев сохраняем для последующего разбиения.
	text = strings.TrimPrefix(text, "\uFEFF")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.TrimSpace(text)
	if strings.ContainsRune(text, 0) {
		return "", fmt.Errorf("документ содержит NUL; проверьте кодировку")
	}
	if text == "" {
		return "", fmt.Errorf("пустой документ")
	}
	return text, nil
}

// extractDOCX собирает основной текст Word по абзацам. Колонтитулы, изображения
// и сноски лежат в других частях архива и здесь не обрабатываются.
func extractDOCX(data []byte) (string, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("DOCX: неверный ZIP: %w", err)
	}
	// DOCX — ZIP с XML внутри. Ничего не распаковываем на диск: имя файла не может выйти за каталог.
	var document *zip.File
	for _, file := range archive.File {
		if file.Name == "word/document.xml" {
			if document != nil {
				return "", fmt.Errorf("DOCX: повторяется document.xml")
			}
			document = file
		}
	}
	if document == nil {
		return "", fmt.Errorf("DOCX: нет word/document.xml")
	}
	if document.UncompressedSize64 > maxXMLBytes {
		return "", fmt.Errorf("DOCX: XML больше 16 MiB")
	}
	reader, err := document.Open()
	if err != nil {
		return "", fmt.Errorf("DOCX: открыть XML: %w", err)
	}
	defer reader.Close()
	// Проверяем фактически прочитанный размер, а не только заявленный размер в ZIP.
	// Дополнительный байт позволяет отличить ровно допустимый объём от превышения.
	xmlData, err := io.ReadAll(io.LimitReader(reader, maxXMLBytes+1))
	if err != nil {
		return "", fmt.Errorf("DOCX: чтение ZIP: %w", err)
	}
	if len(xmlData) > maxXMLBytes {
		return "", fmt.Errorf("DOCX: XML больше 16 MiB")
	}
	return parseDocumentXML(xmlData)
}

// parseDocumentXML читает абзацы из уже распакованного word/document.xml.
// Здесь только правила XML; поиск файла в ZIP и лимиты остаются в extractDOCX.
func parseDocumentXML(xmlData []byte) (string, error) {
	decoder := xml.NewDecoder(bytes.NewReader(xmlData))
	// paragraph накапливает один w:p, output — весь документ.
	// Внутри w:t читается текст, а данные оформления за его пределами игнорируются.
	var output, paragraph strings.Builder
	insideParagraph, insideText, heading := false, false, false
	// depth отслеживает вложенность XML, чтобы не принять несколько корневых элементов.
	rootSeen := false
	depth := 0
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("DOCX: повреждённый XML: %w", err)
		}
		switch element := token.(type) {
		case xml.StartElement:
			if rootSeen && depth == 0 {
				return "", fmt.Errorf("DOCX: несколько корневых XML-элементов")
			}
			depth++
			if !rootSeen {
				if element.Name.Space != wordNamespace || element.Name.Local != "document" {
					return "", fmt.Errorf("DOCX: неподдерживаемый корневой XML-элемент")
				}
				rootSeen = true
			}
			if element.Name.Space != wordNamespace {
				continue
			}
			switch element.Name.Local {
			case "p":
				// Один буфер рассчитан на один абзац. Вложенный абзац нельзя молча
				// начать заново: так потерялся бы уже накопленный текст внешнего.
				if insideParagraph {
					return "", fmt.Errorf("DOCX: вложенные абзацы не поддерживаются")
				}
				insideParagraph, heading = true, false
				paragraph.Reset()
			case "pStyle":
				// Приводим известные стили заголовка к общей разметке чанкера.
				// Произвольные стили из styles.xml здесь не разрешаются.
				for _, attr := range element.Attr {
					style := strings.ToLower(attr.Value)
					if attr.Name.Local == "val" && (strings.HasPrefix(style, "heading") || strings.HasPrefix(style, "заголовок")) {
						heading = true
					}
				}
			case "t":
				insideText = insideParagraph
			case "tab":
				if insideParagraph {
					paragraph.WriteString("\t")
				}
			case "br", "cr":
				if insideParagraph {
					paragraph.WriteString("\n")
				}
			}
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(element)) != "" {
				return "", fmt.Errorf("DOCX: текст вне корневого XML-элемента")
			}
			// Несколько w:t часто означают лишь разное оформление одного предложения.
			if insideText {
				paragraph.Write(element)
			}
		case xml.EndElement:
			depth--
			if element.Name.Space != wordNamespace {
				continue
			}
			switch element.Name.Local {
			case "t":
				insideText = false
			case "p":
				text := strings.TrimSpace(paragraph.String())
				if text != "" {
					// Граница смыслового блока — абзац, а не отдельный XML-элемент w:t.
					if output.Len() > 0 {
						output.WriteString("\n\n")
					}
					if heading {
						output.WriteString("# ")
					}
					output.WriteString(text)
				}
				insideParagraph = false
			}
		}
	}
	if !rootSeen {
		return "", fmt.Errorf("DOCX: пустой XML")
	}
	return output.String(), nil
}

// Some malformed PDFs cause the parser to panic.
func extractPDF(data []byte) (text string, err error) {
	defer func() {
		if recover() != nil {
			text, err = "", fmt.Errorf("PDF: повреждённый файл")
		}
	}()
	document, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("PDF: повреждённый или зашифрованный файл")
	}
	if document.NumPage() > 500 {
		return "", fmt.Errorf("PDF: максимум 500 страниц")
	}
	output, err := document.GetPlainText()
	if err != nil {
		return "", fmt.Errorf("PDF: не удалось извлечь текст")
	}
	contents, err := io.ReadAll(io.LimitReader(output, maxXMLBytes+1))
	if err != nil || len(contents) > maxXMLBytes {
		return "", fmt.Errorf("PDF: не удалось прочитать текст или превышен лимит")
	}
	return string(contents), nil
}
